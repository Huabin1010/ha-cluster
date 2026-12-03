package service

import (
	"context"
	"os"
	"strconv"
	"time"

	"github.com/google/uuid"

	"ha-cluster/internal/models"
)

func defaultIdleSuspendHours() int {
	if v := os.Getenv("HA_IDLE_SUSPEND_HOURS"); v != "" {
		if h, err := strconv.Atoi(v); err == nil && h > 0 {
			return h
		}
	}
	return 0
}

// effectiveIdleSuspendHours returns the active idle threshold in hours.
// Workspace field wins when > 0; otherwise the process default (env or 0=off).
func effectiveIdleSuspendHours(w models.Workspace) int {
	if w.IdleSuspendHours > 0 {
		return w.IdleSuspendHours
	}
	return defaultIdleSuspendHours()
}

func idleThreshold(w models.Workspace) (time.Duration, bool) {
	h := effectiveIdleSuspendHours(w)
	if h <= 0 {
		return 0, false
	}
	return time.Duration(h) * time.Hour, true
}

func (a *App) touchWorkspaceActivity(ctx context.Context, w *models.Workspace) {
	now := time.Now()
	w.LastActivityAt = now
	w.UpdatedAt = now
	_ = a.Store.UpdateWorkspace(ctx, w)
}

// SuspendIdleWorkspaces stops running workspaces that exceeded idle threshold.
// Disabled by default (threshold 0); enable via workspace idle_suspend_hours or HA_IDLE_SUSPEND_HOURS.
func (a *App) SuspendIdleWorkspaces(ctx context.Context) (suspended int, err error) {
	wss, err := a.Store.ListWorkspaces(ctx, nil)
	if err != nil {
		return 0, err
	}
	now := time.Now()
	for _, w := range wss {
		if models.DestroyReviewInFlight(w.Status) {
			continue
		}
		if w.Status != models.WSRunning && w.Status != models.WSDegraded {
			continue
		}
		thresh, enabled := idleThreshold(w)
		if !enabled {
			continue
		}
		last := w.LastActivityAt
		if last.IsZero() {
			last = w.UpdatedAt
		}
		if last.IsZero() {
			last = w.CreatedAt
		}
		if now.Sub(last) < thresh {
			continue
		}
		if models.IsK8sRuntime(w.Runtime) {
			continue
		}
		if err := a.Runtime.Stop(ctx, w.ID); err != nil {
			continue
		}
		hours := effectiveIdleSuspendHours(w)
		w.Status = models.WSSuspended
		w.DesiredStatus = models.WSSuspended
		w.UpdatedAt = now
		if err := a.Store.UpdateWorkspace(ctx, &w); err != nil {
			continue
		}
		suspended++
		_ = a.Store.AddAudit(ctx, models.AuditLog{
			ActorUserID: w.OwnerUserID, Action: "workspace.idle_suspend",
			ResourceType: "workspace", ResourceID: w.ID.String(),
			Meta: map[string]any{"idle_hours": hours},
		})
	}
	return suspended, nil
}

// WakeWorkspaceIfSuspended starts a suspended workspace (e.g. before SSH).
func (a *App) WakeWorkspaceIfSuspended(ctx context.Context, w *models.Workspace) error {
	if w.Status != models.WSSuspended && w.Status != models.WSStopped {
		return nil
	}
	if !models.IsK8sRuntime(w.Runtime) {
		if err := a.Runtime.Start(ctx, w.ID); err != nil {
			return err
		}
	}
	now := time.Now()
	w.Status = models.WSRunning
	w.DesiredStatus = models.WSRunning
	w.LastActivityAt = now
	w.UpdatedAt = now
	return a.Store.UpdateWorkspace(ctx, w)
}

// ApplyResizeImmediately is the HTTP entry for resize. Admins apply upgrades
// immediately inside RequestResize; downgrades and member requests stay pending.
func (a *App) ApplyResizeImmediately(ctx context.Context, actor models.User, id uuid.UUID, cpu, mem, disk int64) (*models.Workspace, error) {
	return a.RequestResize(ctx, actor, id, cpu, mem, disk)
}
