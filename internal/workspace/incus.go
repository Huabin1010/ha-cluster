package workspace

import (
	"archive/tar"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"ha-cluster/internal/models"
)

func hostPortFree(port int) bool {
	l, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", port))
	if err != nil {
		return false
	}
	_ = l.Close()
	return true
}

// firstFreeHostPort only probes the OS listener table. It is not enough to pick
// a workspace port: a stopped Incus instance keeps its proxy device declaration
// without holding the socket, so its port looks free while it is still claimed.
func firstFreeHostPort(minPort, maxPort int, skip map[int]bool) (int, error) {
	for port := minPort; port <= maxPort; port++ {
		if skip[port] {
			continue
		}
		if hostPortFree(port) {
			return port, nil
		}
	}
	return 0, fmt.Errorf("no free host port in range %d-%d", minPort, maxPort)
}

func portFromListen(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if idx := strings.LastIndex(s, ":"); idx >= 0 {
		s = s[idx+1:]
	}
	if p, err := strconv.Atoi(s); err == nil && p > 0 {
		return p
	}
	return 0
}

type incusDeviceJSON struct {
	Type   string `json:"type"`
	Listen string `json:"listen"`
}

type incusInstanceJSON struct {
	Name            string                     `json:"name"`
	Devices         map[string]incusDeviceJSON `json:"devices"`
	ExpandedDevices map[string]incusDeviceJSON `json:"expanded_devices"`
}

// IncusRuntime shells out to the incus CLI on this machine.
type IncusRuntime struct {
	Bin   string
	Image string

	portMu       sync.Mutex
	portReserved map[int]bool
}

// incusClaimedPorts collects host ports already declared by Incus proxy devices
// (ssh-proxy and ing-*). Declarations outlive the OS listener: after a node
// reboot the containers are down but the devices still own the ports, so a bare
// net.Listen probe would hand out a port that another workspace already declared.
func (r *IncusRuntime) incusClaimedPorts(ctx context.Context) map[int]bool {
	out, err := r.cmd(ctx, "list", "-f", "json").CombinedOutput()
	if err != nil {
		return nil
	}
	var insts []incusInstanceJSON
	if err := json.Unmarshal(out, &insts); err != nil {
		return nil
	}
	claimed := map[int]bool{}
	addDevices := func(devs map[string]incusDeviceJSON) {
		for _, d := range devs {
			if d.Type != "proxy" {
				continue
			}
			if p := portFromListen(d.Listen); p > 0 {
				claimed[p] = true
			}
		}
	}
	for _, in := range insts {
		addDevices(in.Devices)
		addDevices(in.ExpandedDevices)
	}
	return claimed
}

// allocateHostPort reserves a port that is neither declared by any Incus proxy
// device nor bound on the host. The reservation lives until releasePort so two
// concurrent launches cannot pick the same port before the device exists.
func (r *IncusRuntime) allocateHostPort(ctx context.Context, minPort, maxPort int) (int, error) {
	r.portMu.Lock()
	defer r.portMu.Unlock()
	skip := r.incusClaimedPorts(ctx)
	for port := range r.portReserved {
		if skip == nil {
			skip = map[int]bool{}
		}
		skip[port] = true
	}
	port, err := firstFreeHostPort(minPort, maxPort, skip)
	if err != nil {
		return 0, err
	}
	if r.portReserved == nil {
		r.portReserved = map[int]bool{}
	}
	r.portReserved[port] = true
	return port, nil
}

func (r *IncusRuntime) releasePort(port int) {
	r.portMu.Lock()
	delete(r.portReserved, port)
	r.portMu.Unlock()
}

func NewIncusRuntime() *IncusRuntime {
	bin := os.Getenv("HA_INCUS_BIN")
	if bin == "" {
		bin = "incus"
	}
	img := os.Getenv("HA_INCUS_IMAGE")
	if img == "" {
		img = "images:ubuntu/24.04"
	}
	return &IncusRuntime{Bin: bin, Image: img}
}

func Available() bool {
	bin := os.Getenv("HA_INCUS_BIN")
	if bin == "" {
		bin = "incus"
	}
	_, err := exec.LookPath(bin)
	return err == nil
}

func instName(id uuid.UUID) string {
	return "ha-" + strings.ReplaceAll(id.String()[:8], "-", "")
}

func (r *IncusRuntime) cmd(ctx context.Context, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, r.Bin, args...)
	c.Env = os.Environ()
	return c
}

func (r *IncusRuntime) Launch(ctx context.Context, w models.Workspace, node models.Node, sshKeys []string) (Instance, error) {
	lc := LaunchContextFrom(ctx, sshKeys)
	spec := w.Spec()
	name := instName(w.ID)
	mem := fmt.Sprintf("%dMiB", spec.MemBytes/(1024*1024))
	cpu := fmt.Sprintf("%d", spec.CPUMilli/1000)
	if spec.CPUMilli < 1000 {
		cpu = "1"
	}
	args := []string{"launch", r.Image, name,
		"--config", "limits.memory=" + mem,
		"--config", "limits.cpu=" + cpu,
		"--config", "limits.processes=512",
		"--config", "security.nesting=true",
	}
	if pool := r.ensureQuotaPool(ctx); pool != "" {
		args = append(args, "--storage", pool)
	}
	if size := diskSizeArg(spec.DiskBytes); size != "" {
		args = append(args, "-d", "root,size="+size)
	}
	out, err := r.cmd(ctx, args...).CombinedOutput()
	if err != nil {
		return Instance{}, fmt.Errorf("incus launch: %w: %s", err, out)
	}
	if err := r.waitContainerExecReady(ctx, name); err != nil {
		_ = r.Destroy(context.Background(), w.ID)
		return Instance{}, err
	}
	if err := r.ensureContainerNetwork(ctx, name); err != nil {
		_ = r.Destroy(context.Background(), w.ID)
		return Instance{}, err
	}
	if err := r.applyRootSize(ctx, name, diskSizeArg(spec.DiskBytes)); err != nil {
		_ = r.Destroy(context.Background(), w.ID)
		return Instance{}, err
	}

	hostPort, err := r.allocateHostPort(ctx, 22001, 23999)
	if err != nil {
		_ = r.Destroy(context.Background(), w.ID)
		return Instance{}, fmt.Errorf("allocate ssh port: %w", err)
	}
	// Once the device below is added Incus owns the port; keep it reserved only
	// until then so a failure here does not leak the reservation.
	defer r.releasePort(hostPort)
	proxyArgs := []string{"config", "device", "add", name, "ssh-proxy", "proxy",
		fmt.Sprintf("listen=tcp:0.0.0.0:%d", hostPort),
		"connect=tcp:127.0.0.1:22",
	}
	if out, err := r.cmd(ctx, proxyArgs...).CombinedOutput(); err != nil {
		_ = r.Destroy(context.Background(), w.ID)
		return Instance{}, fmt.Errorf("incus proxy device add: %w: %s", err, out)
	}

	if out, err := r.cmd(ctx, "exec", name, "--", "mkdir", "-p", "/var/lib/ha-workspace").CombinedOutput(); err != nil {
		_ = r.Destroy(context.Background(), w.ID)
		return Instance{}, fmt.Errorf("workspace dir: %w: %s", err, out)
	}

	if len(lc.SSHKeys) > 0 {
		var injectErr error
		for attempt := 0; attempt < 3; attempt++ {
			if attempt > 0 {
				select {
				case <-ctx.Done():
					injectErr = ctx.Err()
					break
				case <-time.After(500 * time.Millisecond):
				}
			}
			injectErr = r.injectKeys(ctx, name, lc.SSHKeys)
			if injectErr == nil {
				break
			}
		}
		if injectErr != nil {
			_ = r.Destroy(context.Background(), w.ID)
			return Instance{}, fmt.Errorf("inject keys failed: %w", injectErr)
		}
	}
	if err := r.ensureSSH(ctx, name); err != nil {
		_ = r.Destroy(context.Background(), w.ID)
		return Instance{}, fmt.Errorf("workspace ssh: %w", err)
	}
	if err := r.installWorkspaceDocker(ctx, name); err != nil {
		_ = r.Destroy(context.Background(), w.ID)
		return Instance{}, fmt.Errorf("install workspace docker: %w", err)
	}
	if err := r.ensureDockerCompose(ctx, name); err != nil {
		_ = r.Destroy(context.Background(), w.ID)
		return Instance{}, fmt.Errorf("install docker compose: %w", err)
	}
	// docker/fuse offline apt -f can remove openssh-server after the first
	// ensureSSH. Re-check before returning a "running" workspace.
	if err := r.ensureSSH(ctx, name); err != nil {
		_ = r.Destroy(context.Background(), w.ID)
		return Instance{}, fmt.Errorf("workspace ssh after runtime packages: %w", err)
	}
	if len(lc.DockerRegistries) > 0 {
		if err := r.injectDockerRegistries(ctx, name, lc.DockerRegistries); err != nil {
			_ = r.Destroy(context.Background(), w.ID)
			return Instance{}, fmt.Errorf("inject docker registries failed: %w", err)
		}
	}
	return Instance{
		ID: w.ID, NodeID: node.ID, SSHPort: hostPort,
		HostKeyFP: "incus:" + name, Running: true,
	}, nil
}

func (r *IncusRuntime) injectKeys(ctx context.Context, name string, keys []string) error {
	dir, err := os.MkdirTemp("", "ha-ssh-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	auth := filepath.Join(dir, "authorized_keys")
	if err := os.WriteFile(auth, []byte(strings.Join(keys, "\n")+"\n"), 0600); err != nil {
		return err
	}
	if out, err := r.cmd(ctx, "exec", name, "--", "mkdir", "-p", "/root/.ssh").CombinedOutput(); err != nil {
		return fmt.Errorf("mkdir .ssh: %w: %s", err, out)
	}
	if out, err := r.cmd(ctx, "file", "push", auth, name+"/root/.ssh/authorized_keys").CombinedOutput(); err != nil {
		return fmt.Errorf("file push: %w: %s", err, out)
	}
	if out, err := r.cmd(ctx, "exec", name, "--", "chmod", "700", "/root/.ssh").CombinedOutput(); err != nil {
		return fmt.Errorf("chmod .ssh: %w: %s", err, out)
	}
	if out, err := r.cmd(ctx, "exec", name, "--", "chmod", "600", "/root/.ssh/authorized_keys").CombinedOutput(); err != nil {
		return fmt.Errorf("chmod authorized_keys: %w: %s", err, out)
	}
	_ = r.cmd(ctx, "exec", name, "--", "chown", "-R", "root:root", "/root/.ssh").Run()
	return nil
}

func dockerConfigJSON(regs []models.DockerRegistryCred) ([]byte, error) {
	auths := map[string]map[string]string{}
	for _, reg := range regs {
		if reg.Server == "" {
			continue
		}
		auth := base64.StdEncoding.EncodeToString([]byte(reg.Username + ":" + reg.Password))
		auths["https://"+reg.Server] = map[string]string{"auth": auth}
		auths[reg.Server] = map[string]string{"auth": auth}
	}
	return json.Marshal(map[string]any{"auths": auths})
}

func packWorkspaceDebsTar(debsDir string, debs []string) (string, error) {
	f, err := os.CreateTemp("", "ha-docker-debs-*.tar")
	if err != nil {
		return "", err
	}
	path := f.Name()
	tw := tar.NewWriter(f)
	for _, deb := range debs {
		src := filepath.Join(debsDir, deb)
		info, err := os.Stat(src)
		if err != nil {
			_ = tw.Close()
			_ = f.Close()
			_ = os.Remove(path)
			return "", err
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			_ = tw.Close()
			_ = f.Close()
			_ = os.Remove(path)
			return "", err
		}
		hdr.Name = deb
		if err := tw.WriteHeader(hdr); err != nil {
			_ = tw.Close()
			_ = f.Close()
			_ = os.Remove(path)
			return "", err
		}
		r, err := os.Open(src)
		if err != nil {
			_ = tw.Close()
			_ = f.Close()
			_ = os.Remove(path)
			return "", err
		}
		if _, err := io.Copy(tw, r); err != nil {
			_ = r.Close()
			_ = tw.Close()
			_ = f.Close()
			_ = os.Remove(path)
			return "", err
		}
		_ = r.Close()
	}
	if err := tw.Close(); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func (r *IncusRuntime) waitContainerExecReady(ctx context.Context, name string) error {
	for attempt := 0; attempt < 60; attempt++ {
		if _, err := r.cmd(ctx, "exec", name, "--", "true").CombinedOutput(); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("container %s not exec-ready", name)
}

// ensureContainerNetwork 为 cloud rootfs 导入的镜像补 eth0 DHCP（cloud-init 在 bake 后常为 disabled）。
func (r *IncusRuntime) ensureContainerNetwork(ctx context.Context, name string) error {
	script := `set -e
mkdir -p /etc/systemd/network
cat >/etc/systemd/network/10-eth0.network <<'EOF'
[Match]
Name=eth0

[Network]
DHCP=ipv4
EOF
systemctl restart systemd-networkd 2>/dev/null || true
`
	out, err := r.cmd(ctx, "exec", name, "--", "bash", "-lc", script).CombinedOutput()
	if err != nil {
		return fmt.Errorf("configure eth0 dhcp: %w: %s", err, out)
	}
	return r.waitContainerIPv4(ctx, name)
}

// waitContainerIPv4 等 eth0 DHCP。不在这里 ping 外网：docker 尚未启动时 NAT 偶发未就绪，
// 硬等 90s ping 会把每次 Launch 拖死。
func (r *IncusRuntime) waitContainerIPv4(ctx context.Context, name string) error {
	check := "ip -4 addr show eth0 2>/dev/null | grep -q 'inet '"
	for attempt := 0; attempt < 25; attempt++ {
		if _, err := r.cmd(ctx, "exec", name, "--", "bash", "-lc", check).CombinedOutput(); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	out, _ := r.cmd(ctx, "exec", name, "--", "ip", "-4", "addr", "show").CombinedOutput()
	return fmt.Errorf("eth0 has no IPv4 after 25s: %s", strings.TrimSpace(string(out)))
}

func workspaceDebsDir() string {
	if d := strings.TrimSpace(os.Getenv("HA_WORKSPACE_DEBS_DIR")); d != "" {
		return d
	}
	return "/var/lib/ha-cluster/workspace-debs"
}

// holdOpenSSHAndFixBroken repairs broken deps from offline docker/fuse debs
// without uninstalling sshd. snacks-1 lost openssh-server to apt-get -f
// against /tmp/ha-fuse-debs after Launch had already started sshd.
func holdOpenSSHAndFixBroken(archivesDir string) string {
	return "apt-mark hold openssh-server openssh-sftp-server >/dev/null 2>&1 || true; " +
		"apt-get -f install -y -qq --no-remove -o Dir::Cache::archives=" + archivesDir
}

func (r *IncusRuntime) installWorkspaceDocker(ctx context.Context, name string) error {
	if _, err := r.cmd(ctx, "exec", name, "--", "/usr/bin/docker", "--version").CombinedOutput(); err == nil {
		_ = r.ensureFuseOverlayfs(ctx, name)
		_ = r.ensureNestedDockerStorage(ctx, name)
		return nil
	}

	debsDir := workspaceDebsDir()
	entries, err := os.ReadDir(debsDir)
	if err != nil || len(entries) == 0 {
		return fmt.Errorf("docker missing in image and no offline debs under %s (re-run install-incus from Depot)", debsDir)
	}
	var debs []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".deb") {
			continue
		}
		debs = append(debs, e.Name())
	}
	if len(debs) == 0 {
		return fmt.Errorf("no .deb files in %s", debsDir)
	}

	if err := r.waitContainerExecReady(ctx, name); err != nil {
		return err
	}

	tarPath, err := packWorkspaceDebsTar(debsDir, debs)
	if err != nil {
		return err
	}
	defer os.Remove(tarPath)

	if out, err := r.cmd(ctx, "exec", name, "--", "mkdir", "-p", "/tmp/ha-docker-debs").CombinedOutput(); err != nil {
		return fmt.Errorf("mkdir debs in container: %w: %s", err, out)
	}
	if out, err := r.cmd(ctx, "file", "push", tarPath, name+"/tmp/ha-docker-debs.tar").CombinedOutput(); err != nil {
		return fmt.Errorf("push debs tar: %w: %s", err, out)
	}
	script := "export DEBIAN_FRONTEND=noninteractive; " +
		"tar -xf /tmp/ha-docker-debs.tar -C /tmp/ha-docker-debs; " +
		"dpkg -i /tmp/ha-docker-debs/*.deb 2>/dev/null || true; " +
		holdOpenSSHAndFixBroken("/tmp/ha-docker-debs") + "; " +
		"rm -f /tmp/ha-docker-debs.tar; " +
		"systemctl enable --now docker || service docker start || true"
	if out, err := r.cmd(ctx, "exec", name, "--env", "DEBIAN_FRONTEND=noninteractive", "--", "bash", "-lc", script).CombinedOutput(); err != nil {
		return fmt.Errorf("dpkg docker: %w: %s", err, out)
	}
	if out, err := r.cmd(ctx, "exec", name, "--", "/usr/bin/docker", "--version").CombinedOutput(); err != nil {
		return fmt.Errorf("docker not available after offline install: %w: %s", err, out)
	}
	_ = r.ensureFuseOverlayfs(ctx, name)
	_ = r.ensureNestedDockerStorage(ctx, name)
	return nil
}

func fuseDebNames(debsDir string) []string {
	entries, err := os.ReadDir(debsDir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".deb") {
			continue
		}
		n := strings.ToLower(e.Name())
		if strings.HasPrefix(n, "fuse-overlayfs") ||
			strings.HasPrefix(n, "libfuse") ||
			strings.HasPrefix(n, "fuse3") ||
			strings.HasPrefix(n, "fuse_") {
			names = append(names, e.Name())
		}
	}
	return names
}

// ensureFuseOverlayfs installs fuse-overlayfs from workspace-debs when the
// baked image only has docker.io. Nested overlay2 cannot use an Incus idmapped
// root ("idmapped layers are currently not supported"); fuse-overlayfs can.
func (r *IncusRuntime) ensureFuseOverlayfs(ctx context.Context, name string) error {
	if _, err := r.cmd(ctx, "exec", name, "--", "bash", "-lc",
		"command -v fuse-overlayfs >/dev/null 2>&1 || test -x /usr/bin/fuse-overlayfs").CombinedOutput(); err == nil {
		return nil
	}
	debsDir := workspaceDebsDir()
	debs := fuseDebNames(debsDir)
	if len(debs) == 0 {
		return fmt.Errorf("fuse-overlayfs missing in workspace and no fuse debs under %s", debsDir)
	}
	tarPath, err := packWorkspaceDebsTar(debsDir, debs)
	if err != nil {
		return err
	}
	defer os.Remove(tarPath)
	if out, err := r.cmd(ctx, "exec", name, "--", "mkdir", "-p", "/tmp/ha-fuse-debs").CombinedOutput(); err != nil {
		return fmt.Errorf("mkdir fuse debs: %w: %s", err, out)
	}
	if out, err := r.cmd(ctx, "file", "push", tarPath, name+"/tmp/ha-fuse-debs.tar").CombinedOutput(); err != nil {
		return fmt.Errorf("push fuse debs: %w: %s", err, out)
	}
	script := "export DEBIAN_FRONTEND=noninteractive; " +
		"tar -xf /tmp/ha-fuse-debs.tar -C /tmp/ha-fuse-debs; " +
		"dpkg -i /tmp/ha-fuse-debs/*.deb 2>/dev/null || true; " +
		holdOpenSSHAndFixBroken("/tmp/ha-fuse-debs") + " >/dev/null 2>&1 || true; " +
		"rm -rf /tmp/ha-fuse-debs /tmp/ha-fuse-debs.tar; " +
		"command -v fuse-overlayfs"
	if out, err := r.cmd(ctx, "exec", name, "--env", "DEBIAN_FRONTEND=noninteractive", "--", "bash", "-lc", script).CombinedOutput(); err != nil {
		return fmt.Errorf("install fuse-overlayfs: %w: %s", err, out)
	}
	return nil
}

// ensureNestedDockerStorage prefers fuse-overlayfs so image layers are shared.
// Kernel overlay2 fails on Incus idmapped roots (dmesg: "idmapped layers are
// currently not supported"). vfs is the last-resort driver and copies every layer.
func (r *IncusRuntime) ensureNestedDockerStorage(ctx context.Context, name string) error {
	script := `set -e
mkdir -p /etc/docker
want=vfs
if [ -x /usr/bin/fuse-overlayfs ] || command -v fuse-overlayfs >/dev/null 2>&1; then
  want=fuse-overlayfs
fi
cur=$(docker info --format '{{.Driver}}' 2>/dev/null || true)
if [ "$cur" = "$want" ] && docker info >/dev/null 2>&1; then
  exit 0
fi
printf '%s\n' "{\"storage-driver\":\"$want\"}" > /etc/docker/daemon.json
systemctl unmask docker 2>/dev/null || true
systemctl enable --now docker 2>/dev/null || service docker start 2>/dev/null || true
systemctl restart docker 2>/dev/null || service docker restart 2>/dev/null || true
for i in $(seq 1 20); do
  if docker info >/dev/null 2>&1; then exit 0; fi
  sleep 1
done
exit 0
`
	out, err := r.cmd(ctx, "exec", name, "--", "bash", "-lc", script).CombinedOutput()
	if err != nil {
		return fmt.Errorf("nested docker storage: %w: %s", err, out)
	}
	return nil
}

func composePluginHostPath() string {
	if p := strings.TrimSpace(os.Getenv("HA_DOCKER_COMPOSE_BIN")); p != "" {
		return p
	}
	return "/var/lib/ha-cluster/docker-compose"
}

// ensureDockerCompose installs the Compose v2 CLI plugin so `docker compose` works
// inside the workspace (the baked image only has docker.io, no plugin).
func (r *IncusRuntime) ensureDockerCompose(ctx context.Context, name string) error {
	if _, err := r.cmd(ctx, "exec", name, "--", "docker", "compose", "version").CombinedOutput(); err == nil {
		return nil
	}
	hostBin := composePluginHostPath()
	if st, err := os.Stat(hostBin); err != nil || st.IsDir() || st.Size() < 1024 {
		return fmt.Errorf("docker compose plugin missing on worker (%s); place linux-x86_64 binary there", hostBin)
	}
	if out, err := r.cmd(ctx, "exec", name, "--", "mkdir", "-p", "/usr/local/lib/docker/cli-plugins").CombinedOutput(); err != nil {
		return fmt.Errorf("mkdir compose plugin dir: %w: %s", err, out)
	}
	if out, err := r.cmd(ctx, "file", "push", hostBin, name+"/usr/local/lib/docker/cli-plugins/docker-compose").CombinedOutput(); err != nil {
		return fmt.Errorf("push compose plugin: %w: %s", err, out)
	}
	if out, err := r.cmd(ctx, "exec", name, "--", "chmod", "755", "/usr/local/lib/docker/cli-plugins/docker-compose").CombinedOutput(); err != nil {
		return fmt.Errorf("chmod compose plugin: %w: %s", err, out)
	}
	if out, err := r.cmd(ctx, "exec", name, "--", "docker", "compose", "version").CombinedOutput(); err != nil {
		return fmt.Errorf("docker compose still missing: %w: %s", err, out)
	}
	return nil
}

func (r *IncusRuntime) injectDockerRegistries(ctx context.Context, name string, regs []models.DockerRegistryCred) error {
	raw, err := dockerConfigJSON(regs)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "ha-docker-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	cfg := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfg, raw, 0600); err != nil {
		return err
	}
	if out, err := r.cmd(ctx, "exec", name, "--", "mkdir", "-p", "/root/.docker").CombinedOutput(); err != nil {
		return fmt.Errorf("mkdir .docker: %w: %s", err, out)
	}
	if out, err := r.cmd(ctx, "file", "push", cfg, name+"/root/.docker/config.json").CombinedOutput(); err != nil {
		return fmt.Errorf("push docker config: %w: %s", err, out)
	}
	if out, err := r.cmd(ctx, "exec", name, "--", "chmod", "600", "/root/.docker/config.json").CombinedOutput(); err != nil {
		return fmt.Errorf("chmod docker config: %w: %s", err, out)
	}
	return nil
}

func incusAlreadyRunning(out string) bool {
	s := strings.ToLower(out)
	return strings.Contains(s, "already running")
}

func incusAlreadyStopped(out string) bool {
	s := strings.ToLower(out)
	return strings.Contains(s, "already stopped") ||
		strings.Contains(s, "isn't running") ||
		strings.Contains(s, "is not running") ||
		strings.Contains(s, "not running")
}

func (r *IncusRuntime) Stop(ctx context.Context, id uuid.UUID) error {
	out, err := r.cmd(ctx, "stop", instName(id), "--force").CombinedOutput()
	if err != nil && !incusAlreadyStopped(string(out)) {
		return fmt.Errorf("incus stop: %w: %s", err, out)
	}
	return nil
}

func (r *IncusRuntime) Start(ctx context.Context, id uuid.UUID) error {
	name := instName(id)
	out, err := r.cmd(ctx, "start", name).CombinedOutput()
	if err != nil && !incusAlreadyRunning(string(out)) {
		return fmt.Errorf("incus start: %w: %s", err, out)
	}
	if err := r.waitContainerExecReady(ctx, name); err != nil {
		return err
	}
	if err := r.ensureSSH(ctx, name); err != nil {
		return err
	}
	return nil
}

func (r *IncusRuntime) ensureSSH(ctx context.Context, name string) error {
	if out, err := r.cmd(ctx, "exec", name, "--", "ssh-keygen", "-A").CombinedOutput(); err != nil {
		return fmt.Errorf("ssh-keygen -A: %w: %s", err, out)
	}
	// After cold start, systemd/dbus is often not ready yet; retry then fall back
	// to starting sshd without systemctl. Always verify :22 is listening before success
	// (systemctl enable --now can return 0 while sshd never binds).
	script := `set -e
listening() { ss -lnt 2>/dev/null | grep -qE ':22[[:space:]]' || pgrep -x sshd >/dev/null 2>&1; }
# Ensure openssh-server exists (minimal images may lack it).
if ! command -v sshd >/dev/null 2>&1 && [ ! -x /usr/sbin/sshd ]; then
  export DEBIAN_FRONTEND=noninteractive
  (apt-get update -qq && apt-get install -y -qq openssh-server) >/tmp/ha-ssh-apt.log 2>&1 || true
fi
apt-mark hold openssh-server openssh-sftp-server >/dev/null 2>&1 || true
for i in $(seq 1 45); do
  if listening; then exit 0; fi
  if systemctl is-system-running >/dev/null 2>&1; then break; fi
  if [ -S /run/systemd/private ] || [ -S /run/dbus/system_bus_socket ] || [ -S /var/run/dbus/system_bus_socket ]; then
    break
  fi
  sleep 1
done
systemctl reset-failed ssh.service ssh.socket sshd.service 2>/dev/null || true
systemctl enable --now ssh 2>/dev/null || true
systemctl enable --now sshd 2>/dev/null || true
systemctl start ssh 2>/dev/null || true
systemctl start sshd 2>/dev/null || true
if command -v service >/dev/null 2>&1; then
  service ssh start 2>/dev/null || service sshd start 2>/dev/null || true
fi
if [ -x /usr/sbin/sshd ]; then
  pgrep -x sshd >/dev/null 2>&1 || /usr/sbin/sshd || true
fi
for i in $(seq 1 20); do
  if listening; then exit 0; fi
  sleep 1
done
echo "failed to start sshd (nothing listening on :22)" >&2
ss -lnt 2>/dev/null || true
systemctl status ssh sshd --no-pager 2>/dev/null || true
exit 1
`
	out, err := r.cmd(ctx, "exec", name, "--", "bash", "-lc", script).CombinedOutput()
	if err != nil {
		return fmt.Errorf("ensure ssh: %w: %s", err, out)
	}
	return nil
}

func (r *IncusRuntime) Destroy(ctx context.Context, id uuid.UUID) error {
	out, err := r.cmd(ctx, "delete", instName(id), "--force").CombinedOutput()
	if err != nil {
		return fmt.Errorf("incus delete: %w: %s", err, out)
	}
	return nil
}

func (r *IncusRuntime) Resize(ctx context.Context, w models.Workspace) error {
	name := instName(w.ID)
	spec := w.Spec()
	cpu := spec.CPUMilli / 1000
	if cpu < 1 {
		cpu = 1
	}
	mem := fmt.Sprintf("%dMiB", spec.MemBytes/(1024*1024))
	if out, err := r.cmd(ctx, "config", "set", name,
		fmt.Sprintf("limits.cpu=%d", cpu),
		"limits.memory="+mem,
	).CombinedOutput(); err != nil {
		return fmt.Errorf("incus resize cpu/mem: %w: %s", err, out)
	}
	if err := r.applyRootSize(ctx, name, diskSizeArg(spec.DiskBytes)); err != nil {
		return err
	}
	return nil
}

func (r *IncusRuntime) getProxyPort(ctx context.Context, name, deviceName string) int {
	out, err := r.cmd(ctx, "config", "device", "get", name, deviceName, "listen").CombinedOutput()
	if err != nil {
		return 0
	}
	return portFromListen(string(out))
}

func (r *IncusRuntime) Get(ctx context.Context, id uuid.UUID) (Instance, bool) {
	name := instName(id)
	out, err := r.cmd(ctx, "list", name, "-f", "csv").CombinedOutput()
	if err != nil || len(out) == 0 {
		return Instance{}, false
	}
	running := strings.Contains(string(out), "RUNNING")
	port := r.getProxyPort(ctx, name, "ssh-proxy")
	if port == 0 {
		port = 22
	}
	return Instance{ID: id, SSHPort: port, Running: running}, true
}

func (r *IncusRuntime) ExposePort(ctx context.Context, wsID, routeID uuid.UUID, containerPort int) (int, error) {
	name := instName(wsID)
	deviceName := "ing-" + strings.ReplaceAll(routeID.String()[:8], "-", "")
	// 优先使用与容器相同的端口；若已被（host 监听或其他 instance 的 proxy 声明）占用，则动态分配 24000-29999
	hostPort, err := r.allocateHostPort(ctx, containerPort, containerPort)
	if err != nil {
		hostPort, err = r.allocateHostPort(ctx, 24000, 29999)
		if err != nil {
			return 0, fmt.Errorf("allocate ingress host port: %w", err)
		}
	}
	defer r.releasePort(hostPort)
	args := []string{"config", "device", "add", name, deviceName, "proxy",
		fmt.Sprintf("listen=tcp:0.0.0.0:%d", hostPort),
		fmt.Sprintf("connect=tcp:127.0.0.1:%d", containerPort),
	}
	if out, err := r.cmd(ctx, args...).CombinedOutput(); err != nil {
		return 0, fmt.Errorf("incus proxy add ingress: %w: %s", err, out)
	}
	return hostPort, nil
}

func (r *IncusRuntime) UnexposePort(ctx context.Context, wsID, routeID uuid.UUID) error {
	name := instName(wsID)
	deviceName := "ing-" + strings.ReplaceAll(routeID.String()[:8], "-", "")
	_ = r.cmd(ctx, "config", "device", "remove", name, deviceName).Run()
	return nil
}

func (r *IncusRuntime) SyncKeys(ctx context.Context, id uuid.UUID, keys []string) error {
	name := instName(id)
	return r.injectKeys(ctx, name, keys)
}

func PickRuntime() Runtime {
	if os.Getenv("HA_RUNTIME") == "memory" {
		return NewMemoryRuntime()
	}
	if Available() {
		return NewIncusRuntime()
	}
	if os.Getenv("HA_INCUS_IMAGE") != "" || os.Getenv("HA_REQUIRE_INCUS") == "1" {
		return &brokenRuntime{err: fmt.Errorf("incus CLI not found (set HA_INCUS_IMAGE on worker with Incus installed)")}
	}
	return NewMemoryRuntime()
}

type brokenRuntime struct {
	err error
}

func (b *brokenRuntime) Launch(context.Context, models.Workspace, models.Node, []string) (Instance, error) {
	return Instance{}, b.err
}
func (b *brokenRuntime) Stop(context.Context, uuid.UUID) error           { return b.err }
func (b *brokenRuntime) Start(context.Context, uuid.UUID) error          { return b.err }
func (b *brokenRuntime) Destroy(context.Context, uuid.UUID) error        { return b.err }
func (b *brokenRuntime) Resize(context.Context, models.Workspace) error  { return b.err }
func (b *brokenRuntime) Get(context.Context, uuid.UUID) (Instance, bool) { return Instance{}, false }
func (b *brokenRuntime) ExposePort(context.Context, uuid.UUID, uuid.UUID, int) (int, error) {
	return 0, b.err
}
func (b *brokenRuntime) UnexposePort(context.Context, uuid.UUID, uuid.UUID) error { return b.err }
func (b *brokenRuntime) SyncKeys(context.Context, uuid.UUID, []string) error      { return b.err }
