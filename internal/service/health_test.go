package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"ha-cluster/internal/models"
	"ha-cluster/internal/workspace"
)

func fakeAgentForReconcile(t *testing.T, wsID uuid.UUID, running bool) (string, int, *int) {
	t.Helper()
	started := new(int)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/workspaces/get":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(workspace.Instance{ID: wsID, Running: running})
		case "/v1/workspaces/start":
			(*started)++
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "started"})
		default:
			w.WriteHeader(http.StatusOK)
		}
	})
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	return u.Hostname(), port, started
}

func nodeLostWorkspace(t *testing.T, app *App, u *models.User, desired, agentHost string, agentPort int) *models.Workspace {
	t.Helper()
	ctx := context.Background()
	const Gi = 1024 * 1024 * 1024
	p, err := app.CreateProject(ctx, u.ID, "recover", "recover", "test purpose")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := app.CreateWorkspace(ctx, CreateWorkspaceInput{
		ProjectID: p.ID, Name: "dev", Plan: "nano", Arch: models.ArchAMD64, Actor: *u,
	})
	if err != nil {
		t.Fatal(err)
	}
	n, err := app.Store.GetNode(ctx, ws.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	n.HealthStatus = models.NodeHealthy
	n.Ready = true
	n.FabricIP = agentHost
	n.AllocatableCPU = 8000
	n.AllocatableMem = 2 * Gi
	n.AllocatableDisk = 100 * Gi
	if err := app.Store.UpsertNode(ctx, n); err != nil {
		t.Fatal(err)
	}

	ws.Status = models.WSNodeLost
	ws.DesiredStatus = desired
	if err := app.Store.UpdateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}

	rem := workspace.NewRemoteAgentRuntime(app.Store, "token", workspace.NewMemoryRuntime())
	rem.Port = agentPort
	app.Runtime = rem
	return ws
}

func TestReconcileWorkspaceHealthNodeOffline(t *testing.T) {
	app, u := setupApp(t)
	ctx := context.Background()
	const Gi = 1024 * 1024 * 1024

	n := models.Node{
		ID: uuid.New(), Name: "pc-offline", Arch: models.ArchAMD64, Power: "mains", Role: "worker",
		AllocatableCPU: 8000, AllocatableMem: 2 * Gi, AllocatableDisk: 100 * Gi,
		Ready: false, HealthStatus: models.NodeOffline, FabricIP: "10.88.0.11",
	}
	if err := app.Store.UpsertNode(ctx, &n); err != nil {
		t.Fatal(err)
	}

	p, err := app.CreateProject(ctx, u.ID, "lost", "lost", "test purpose")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := app.CreateWorkspace(ctx, CreateWorkspaceInput{
		ProjectID: p.ID, Name: "dev", Plan: "large", Arch: models.ArchAMD64, Actor: *u,
	})
	if err != nil {
		t.Fatal(err)
	}
	ws.NodeID = n.ID
	if err := app.Store.UpdateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}

	updated, err := app.ReconcileWorkspaceHealth(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if updated != 1 {
		t.Fatalf("expected 1 update, got %d", updated)
	}
	got, err := app.Store.GetWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != models.WSNodeLost {
		t.Fatalf("expected node_lost, got %s", got.Status)
	}
}

func TestRefreshNodeHealthAgentProbeMarksOffline(t *testing.T) {
	app, u := setupApp(t)
	ctx := context.Background()
	const Gi = 1024 * 1024 * 1024

	nodes, err := app.Store.ListNodes(ctx)
	if err != nil || len(nodes) == 0 {
		t.Fatal(err)
	}
	nodes[0].LastHeartbeat = time.Now()
	nodes[0].HealthStatus = models.NodeHealthy
	nodes[0].Ready = true
	if err := app.Store.UpsertNode(ctx, &nodes[0]); err != nil {
		t.Fatal(err)
	}

	p, err := app.CreateProject(ctx, u.ID, "probe", "probe", "test purpose")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := app.CreateWorkspace(ctx, CreateWorkspaceInput{
		ProjectID: p.ID, Name: "dev", Plan: "large", Arch: models.ArchAMD64, Actor: *u,
	})
	if err != nil {
		t.Fatal(err)
	}

	rem := workspace.NewRemoteAgentRuntime(app.Store, "token", workspace.NewMemoryRuntime())
	app.Runtime = rem

	_, offline, err := app.RefreshNodeHealth(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if offline == 0 {
		t.Fatal("expected node marked offline when agent unreachable")
	}

	got, err := app.Store.GetWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != models.WSNodeLost {
		t.Fatalf("expected node_lost after probe, got %s", got.Status)
	}
}

func TestReconcileWorkspaceHealthRecoversNodeLost(t *testing.T) {
	app, u := setupApp(t)
	ctx := context.Background()
	const Gi = 1024 * 1024 * 1024

	n := models.Node{
		ID: uuid.New(), Name: "pc-back", Arch: models.ArchAMD64, Power: "mains", Role: "worker",
		AllocatableCPU: 8000, AllocatableMem: 2 * Gi, AllocatableDisk: 100 * Gi,
		Ready: true, HealthStatus: models.NodeHealthy, FabricIP: "10.88.0.12",
	}
	if err := app.Store.UpsertNode(ctx, &n); err != nil {
		t.Fatal(err)
	}
	p, err := app.CreateProject(ctx, u.ID, "back", "back", "test purpose")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := app.CreateWorkspace(ctx, CreateWorkspaceInput{
		ProjectID: p.ID, Name: "dev", Plan: "large", Arch: models.ArchAMD64, Actor: *u,
	})
	if err != nil {
		t.Fatal(err)
	}
	ws.NodeID = n.ID
	ws.Status = models.WSNodeLost
	if err := app.Store.UpdateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}

	updated, err := app.ReconcileWorkspaceHealth(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if updated != 1 {
		t.Fatalf("expected 1 update, got %d", updated)
	}
	got, err := app.Store.GetWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != models.WSRunning {
		t.Fatalf("expected running after node healthy, got %s", got.Status)
	}
}

func TestReconcileDoesNotDegradeK8sWithoutIncus(t *testing.T) {
	app, u := setupApp(t)
	ctx := context.Background()
	p, err := app.CreateProject(ctx, u.ID, "k8s-health", "k8s-health", "test purpose")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := app.CreateWorkspace(ctx, CreateWorkspaceInput{
		ProjectID: p.ID, Name: "ns", Plan: "nano", Arch: models.ArchAMD64,
		Runtime: models.RuntimeK8s, Actor: *u,
	})
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := app.Store.ListNodes(ctx)
	if err != nil || len(nodes) == 0 {
		t.Fatal(err)
	}
	nodes[0].HealthStatus = models.NodeHealthy
	nodes[0].Ready = true
	if err := app.Store.UpsertNode(ctx, &nodes[0]); err != nil {
		t.Fatal(err)
	}
	ws.NodeID = nodes[0].ID
	if err := app.Store.UpdateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	app.Runtime = workspace.NewRemoteAgentRuntime(app.Store, "token", workspace.NewMemoryRuntime())

	updated, err := app.ReconcileWorkspaceHealth(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if updated != 0 {
		t.Fatalf("k8s workspace should not be marked degraded, updates=%d", updated)
	}
	got, err := app.Store.GetWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != models.WSRunning {
		t.Fatalf("expected running, got %s", got.Status)
	}
}

func TestReconcileAutostartsWorkspaceThatWasRunning(t *testing.T) {
	app, u := setupApp(t)
	ctx := context.Background()

	host, port, started := fakeAgentForReconcile(t, uuid.New(), false)
	ws := nodeLostWorkspace(t, app, u, models.WSRunning, host, port)

	updated, err := app.ReconcileWorkspaceHealth(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if updated != 1 {
		t.Fatalf("expected 1 update, got %d", updated)
	}
	if *started != 1 {
		t.Fatalf("expected the agent to start the container once, got %d", *started)
	}
	got, err := app.Store.GetWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != models.WSRunning {
		t.Fatalf("expected running after autostart, got %s", got.Status)
	}
	if got.DesiredStatus != models.WSRunning {
		t.Fatalf("expected desired running, got %q", got.DesiredStatus)
	}
}

func TestReconcileLeavesUserStoppedWorkspaceStoppedOnNodeRecovery(t *testing.T) {
	app, u := setupApp(t)
	ctx := context.Background()

	host, port, started := fakeAgentForReconcile(t, uuid.New(), false)
	ws := nodeLostWorkspace(t, app, u, models.WSStopped, host, port)

	updated, err := app.ReconcileWorkspaceHealth(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if updated != 1 {
		t.Fatalf("expected 1 update, got %d", updated)
	}
	if *started != 0 {
		t.Fatalf("user-stopped workspace must not be started, got %d starts", *started)
	}
	got, err := app.Store.GetWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != models.WSStopped {
		t.Fatalf("expected stopped, got %s", got.Status)
	}
}
