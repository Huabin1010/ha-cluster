package service

import (
	"context"
	"time"

	"github.com/google/uuid"

	"ha-cluster/internal/models"
	"ha-cluster/internal/workspace"
)

func (a *App) nodesWithActiveWorkspaces(ctx context.Context) (map[uuid.UUID]bool, error) {
	wss, err := a.Store.ListWorkspaces(ctx, nil)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]bool)
	for _, w := range wss {
		if w.NodeID == uuid.Nil {
			continue
		}
		switch w.Status {
		case models.WSRunning, models.WSStopped, models.WSSuspended, models.WSDegraded,
			models.WSProvisioning, models.WSNodeLost:
			out[w.NodeID] = true
		}
	}
	return out, nil
}

func workspaceHealthActive(status string) bool {
	switch status {
	case models.WSRunning, models.WSStopped, models.WSSuspended, models.WSDegraded, models.WSNodeLost:
		return true
	default:
		return false
	}
}

// instanceStatus maps agent instance running flag to workspace status.
// Idle-suspended workspaces stay suspended when the container is stopped,
// so the UI does not collapse them into a generic "stopped".
func instanceStatus(running bool, current string) string {
	if running {
		return models.WSRunning
	}
	if current == models.WSSuspended {
		return models.WSSuspended
	}
	return models.WSStopped
}

// maxAutostartsPerPass bounds how many containers one reconcile pass boots.
// A worker that just came back may own 20+ workspaces; starting them all in the
// same pass would spike memory on the node and stall the health loop.
const maxAutostartsPerPass = 1

// reconcileHealthyInstance maps the worker agent's view of the container to a
// workspace status. A workspace that was running when its node dropped offline
// is started again instead of being parked at "stopped".
func (a *App) reconcileHealthyInstance(ctx context.Context, rem *workspace.RemoteAgentRuntime, w models.Workspace, budget *int) string {
	if rem == nil {
		if w.Status == models.WSNodeLost {
			return models.WSRunning
		}
		return w.Status
	}
	inst, ok, err := rem.GetStrict(ctx, w.ID)
	if err != nil || !ok {
		if w.Status == models.WSRunning {
			return models.WSDegraded
		}
		return w.Status
	}
	if inst.Running {
		return models.WSRunning
	}
	if w.Status != models.WSNodeLost || w.DesiredStatus != models.WSRunning {
		return instanceStatus(false, w.Status)
	}
	if *budget <= 0 {
		// Keep node_lost so the next pass picks it up rather than parking it.
		return w.Status
	}
	*budget--
	if err := rem.Start(ctx, w.ID); err != nil {
		_ = a.Store.AddAudit(ctx, models.AuditLog{
			ActorUserID: w.OwnerUserID, Action: "workspace.autostart_failed",
			ResourceType: "workspace", ResourceID: w.ID.String(),
			Meta: map[string]any{"error": err.Error(), "node_id": w.NodeID.String()},
		})
		return models.WSStopped
	}
	// 冷启动后的容器不会再自动同步 SSH 公钥，补推一次，避免「已恢复但登不上」。
	if pubs := a.collectWorkspacePubkeys(ctx, w); len(pubs) > 0 {
		_ = a.Runtime.SyncKeys(ctx, w.ID, pubs)
	}
	_ = a.Store.AddAudit(ctx, models.AuditLog{
		ActorUserID: w.OwnerUserID, Action: "workspace.autostart",
		ResourceType: "workspace", ResourceID: w.ID.String(),
		Meta: map[string]any{"node_id": w.NodeID.String()},
	})
	return models.WSRunning
}

// ReconcileWorkspaceHealth maps node health / agent reality to workspace status.
func (a *App) ReconcileWorkspaceHealth(ctx context.Context) (updated int, err error) {
	wss, err := a.Store.ListWorkspaces(ctx, nil)
	if err != nil {
		return 0, err
	}
	rem, _ := a.Runtime.(*workspace.RemoteAgentRuntime)
	autostartBudget := maxAutostartsPerPass

	for _, w := range wss {
		if !workspaceHealthActive(w.Status) {
			continue
		}
		if w.NodeID == uuid.Nil {
			continue
		}

		n, nerr := a.Store.GetNode(ctx, w.NodeID)
		newStatus := w.Status

		if nerr != nil {
			newStatus = models.WSNodeLost
		} else {
			switch n.HealthStatus {
			case models.NodeOffline:
				newStatus = models.WSNodeLost
			case models.NodeDegraded:
				if w.Status == models.WSRunning {
					newStatus = models.WSDegraded
				}
			case models.NodeHealthy:
				if models.IsK8sRuntime(w.Runtime) {
					if w.Status == models.WSNodeLost || w.Status == models.WSDegraded {
						newStatus = models.WSRunning
					}
					break
				}
				newStatus = a.reconcileHealthyInstance(ctx, rem, w, &autostartBudget)
			}
		}

		if newStatus == w.Status {
			continue
		}
		w.Status = newStatus
		w.UpdatedAt = time.Now()
		if newStatus == models.WSRunning {
			w.DesiredStatus = models.WSRunning
		}
		if err := a.Store.UpdateWorkspace(ctx, &w); err != nil {
			return updated, err
		}
		updated++
	}
	return updated, nil
}
