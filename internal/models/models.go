package models

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	RolePlatformAdmin = "platform_admin"
	RolePlatformOps   = "platform_ops"
	RolePlatformUser  = "platform_user"

	RoleOwner     = "owner"
	RoleAdmin     = "admin"
	RoleDeveloper = "developer"
	RoleViewer    = "viewer"

	UserActive    = "active"
	UserSuspended = "suspended"
	UserDeleted   = "deleted"

	AllocReserved = "reserved"
	AllocActive   = "active"
	AllocReleased = "released"

	WSRequested              = "requested"
	WSProvisioning           = "provisioning"
	WSRunning                = "running"
	WSStopped                = "stopped"
	WSFailed                 = "failed"
	WSRejected               = "rejected"
	WSDestroyRequested       = "destroy_requested"
	WSDestroyPendingPlatform = "destroy_pending_platform"
	WSDestroying             = "destroying"
	WSDestroyed              = "destroyed"
	WSNodeLost               = "node_lost"
	WSDegraded               = "fabric_degraded"
	WSSuspended              = "suspended"

	ResizePending   = "pending"
	ResizeUpgrade   = "upgrade"
	ResizeDowngrade = "downgrade"

	SSHAccessNone    = "none"
	SSHAccessPending = "pending"
	SSHAccessGranted = "granted"
	SSHAccessRevoked = "revoked"

	SSHModeReadWrite = "read_write"
	SSHModeReadOnly  = "read_only"

	RuntimeContainer = "container"
	RuntimeK8s       = "k8s"

	NodeHealthy  = "healthy"
	NodeDegraded = "degraded"
	NodeOffline  = "offline"

	MachineTypeCloud    = "cloud"
	MachineTypeSelf     = "self"
	MachineTypeCustomer = "customer"

	VisShared  = "shared"
	VisPrivate = "private"

	ArchAMD64 = "amd64"
	ArchARM64 = "arm64"
	ArchAny   = "any"
)

type User struct {
	ID           uuid.UUID `json:"id"`
	Username     string    `json:"username"`
	DisplayName  string    `json:"display_name"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	PlatformRole string    `json:"platform_role"`
	Status       string    `json:"status"`
	TokenVersion int       `json:"-"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type SSHKey struct {
	ID          uuid.UUID `json:"id"`
	UserID      uuid.UUID `json:"user_id"`
	Name        string    `json:"name"`
	PublicKey   string    `json:"public_key"`
	Fingerprint string    `json:"fingerprint"`
	CreatedAt   time.Time `json:"created_at"`
}

const (
	ProjectNameMaxRunes    = 128
	ProjectPurposeMinRunes = 2
	ProjectPurposeMaxRunes = 80
)

type Project struct {
	ID               uuid.UUID `json:"id"`
	Name             string    `json:"name"`
	Slug             string    `json:"slug"`
	Purpose          string    `json:"purpose"`
	OwnerID          uuid.UUID `json:"owner_id"`
	OwnerUsername    string    `json:"owner_username,omitempty"`
	OwnerDisplayName string    `json:"owner_display_name,omitempty"`
	Status           string    `json:"status"`
	BudgetCPUMilli   int64     `json:"budget_cpu_milli,omitempty"`
	BudgetMemBytes   int64     `json:"budget_mem_bytes,omitempty"`
	BudgetDiskBytes  int64     `json:"budget_disk_bytes,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
	MyRole           string    `json:"my_role,omitempty"`
	MySSHAccess      string    `json:"my_ssh_access,omitempty"`
	// Sites are live public URLs. Filled on the project list so a row can open the site.
	Sites []ProjectSite `json:"sites,omitempty"`
}

// ProjectSite is one reachable website on a project.
type ProjectSite struct {
	Domain string `json:"domain"`
	URL    string `json:"url"`
}

// NormalizeProjectName trims and collapses whitespace. Names must be English
// (letters, digits, spaces, hyphen, underscore, apostrophe, or dot) and start with a letter.
func NormalizeProjectName(raw string) (string, bool) {
	s := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if s == "" || utf8.RuneCountInString(s) > ProjectNameMaxRunes {
		return "", false
	}
	for i, r := range s {
		if i == 0 {
			if r < 'A' || (r > 'Z' && r < 'a') || r > 'z' {
				return "", false
			}
			continue
		}
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case r == ' ' || r == '.' || r == '_' || r == '-' || r == '\'':
		default:
			return "", false
		}
	}
	return s, true
}

// NormalizeProjectPurpose trims and collapses whitespace. Empty is invalid.
func NormalizeProjectPurpose(raw string) (string, bool) {
	s := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	n := utf8.RuneCountInString(s)
	if n < ProjectPurposeMinRunes || n > ProjectPurposeMaxRunes {
		return "", false
	}
	return s, true
}

func HasProjectPurpose(raw string) bool {
	_, ok := NormalizeProjectPurpose(raw)
	return ok
}

type Membership struct {
	ProjectID uuid.UUID `json:"project_id"`
	UserID    uuid.UUID `json:"user_id"`
	Role      string    `json:"role"`
	SSHAccess string    `json:"ssh_access,omitempty"`
	SSHMode   string    `json:"ssh_mode,omitempty"`
}

type Node struct {
	ID                uuid.UUID `json:"id"`
	Name              string    `json:"name"`
	Arch              string    `json:"arch"`
	Class             string    `json:"class"`
	Power             string    `json:"power"`
	Role              string    `json:"role"`
	FabricIP          string    `json:"fabric_ip"`
	LanIP             string    `json:"lan_ip,omitempty"`
	BreakglassSSH     string    `json:"breakglass_ssh,omitempty"`
	AllocatableCPU    int64     `json:"allocatable_cpu_milli"`
	AllocatableMem    int64     `json:"allocatable_mem_bytes"`
	AllocatableDisk   int64     `json:"allocatable_disk_bytes"`
	UsedCPU           int64     `json:"used_cpu_milli"`
	UsedMem           int64     `json:"used_mem_bytes"`
	UsedDisk          int64     `json:"used_disk_bytes"`
	FabricPath        string    `json:"fabric_path,omitempty"`
	FabricRTTMS       int64     `json:"fabric_rtt_ms,omitempty"`
	HealthStatus      string    `json:"health_status,omitempty"`
	CPUUsagePct       float64   `json:"cpu_usage_pct,omitempty"`
	MemAvailableBytes int64     `json:"mem_available_bytes,omitempty"`
	DiskFreeBytes     int64     `json:"disk_free_bytes,omitempty"`
	MemTotalBytes     int64     `json:"mem_total_bytes"`
	DiskTotalBytes    int64     `json:"disk_total_bytes"`
	Ready             bool      `json:"ready"`
	LastHeartbeat     time.Time `json:"last_heartbeat"`
	MachineType       string    `json:"machine_type,omitempty"`
	Remark            string    `json:"remark,omitempty"`
	Tags              []string  `json:"tags,omitempty"`
}

type Allocation struct {
	ID          uuid.UUID  `json:"id"`
	WorkspaceID uuid.UUID  `json:"workspace_id"`
	ProjectID   uuid.UUID  `json:"project_id"`
	NodeID      uuid.UUID  `json:"node_id"`
	CPUMilli    int64      `json:"cpu_milli"`
	MemBytes    int64      `json:"mem_bytes"`
	DiskBytes   int64      `json:"disk_bytes"`
	Arch        string     `json:"arch"`
	State       string     `json:"state"`
	CreatedAt   time.Time  `json:"created_at"`
	ReleasedAt  *time.Time `json:"released_at,omitempty"`
}

type Workspace struct {
	ID               uuid.UUID `json:"id"`
	ProjectID        uuid.UUID `json:"project_id"`
	Name             string    `json:"name"`
	Plan             string    `json:"plan"`
	Arch             string    `json:"arch"`
	Visibility       string    `json:"visibility"`
	OwnerUserID      uuid.UUID `json:"owner_user_id"`
	NodeID           uuid.UUID `json:"node_id"`
	NodeName         string    `json:"node_name,omitempty"`
	AllocationID     uuid.UUID `json:"allocation_id"`
	Status           string    `json:"status"`
	SSHPort          int       `json:"ssh_port"`
	HostKeyFP        string    `json:"host_key_fp,omitempty"`
	CPUMilli         int64     `json:"cpu_milli,omitempty"`
	MemBytes         int64     `json:"mem_bytes,omitempty"`
	DiskBytes        int64     `json:"disk_bytes,omitempty"`
	PendingCPUMilli  int64     `json:"pending_cpu_milli,omitempty"`
	PendingMemBytes  int64     `json:"pending_mem_bytes,omitempty"`
	PendingDiskBytes int64     `json:"pending_disk_bytes,omitempty"`
	ResizeStatus     string    `json:"resize_status,omitempty"`
	ResizeKind       string    `json:"resize_kind,omitempty"`
	LastActivityAt   time.Time `json:"last_activity_at,omitempty"`
	IdleSuspendHours int       `json:"idle_suspend_hours,omitempty"`
	Runtime          string    `json:"runtime,omitempty"`
	RuntimeRef       string    `json:"runtime_ref,omitempty"`
	// DesiredStatus 是用户期望的运行态（running/stopped/suspended）。
	// Status 会被节点离线改写成 node_lost，DesiredStatus 不受影响，
	// 节点恢复后由 reconcile 依据它把机器拉回 running。
	DesiredStatus string    `json:"desired_status,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
	// ExecReady is nil until the control plane has tried SSH (exec or background probe).
	// running 不等于 exec 可用：false 表示最近 handshake 失败。
	ExecReady     *bool     `json:"exec_ready,omitempty"`
	ExecError     string    `json:"exec_error,omitempty"`
	ExecCheckedAt time.Time `json:"exec_checked_at,omitempty"`
}

// DangerousDestroyItem is a workspace waiting for platform destroy review,
// enriched with project and applicant names for the 危险待审 queue.
type DangerousDestroyItem struct {
	Workspace
	ProjectName          string    `json:"project_name,omitempty"`
	ProjectSlug          string    `json:"project_slug,omitempty"`
	ApplicantUserID      uuid.UUID `json:"applicant_user_id,omitempty"`
	ApplicantUsername    string    `json:"applicant_username,omitempty"`
	ApplicantDisplayName string    `json:"applicant_display_name,omitempty"`
	RequestedAt          time.Time `json:"requested_at,omitempty"`
}

// RestoreStatusAfterDestroyReject returns the operational status to restore
// when a destroy request is rejected. Unknown/empty values fall back to running.
func RestoreStatusAfterDestroyReject(from string) string {
	switch from {
	case WSRunning, WSStopped, WSDegraded, WSSuspended, WSNodeLost, WSFailed:
		return from
	default:
		return WSRunning
	}
}

type AuditLog struct {
	ID               int64          `json:"id"`
	ActorUserID      uuid.UUID      `json:"actor_user_id"`
	ActorUsername    string         `json:"actor_username,omitempty"`
	ActorDisplayName string         `json:"actor_display_name,omitempty"`
	ResourceName     string         `json:"resource_name,omitempty"`
	Action           string         `json:"action"`
	ResourceType     string         `json:"resource_type"`
	ResourceID       string         `json:"resource_id"`
	IP               string         `json:"ip,omitempty"`
	Meta             map[string]any `json:"meta,omitempty"`
	CreatedAt        time.Time      `json:"created_at"`
}

func UserVisibleName(displayName, username string) string {
	if name := strings.TrimSpace(displayName); name != "" {
		return name
	}
	return strings.TrimSpace(username)
}

func metaString(meta map[string]any, key string) string {
	if meta == nil {
		return ""
	}
	s, ok := meta[key].(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

func firstMetaString(meta map[string]any, keys ...string) string {
	for _, key := range keys {
		if name := metaString(meta, key); name != "" {
			return name
		}
	}
	return ""
}

func metaJoinedNames(meta map[string]any) string {
	if meta == nil {
		return ""
	}
	appendName := func(parts []string, raw string) []string {
		if t := strings.TrimSpace(raw); t != "" {
			return append(parts, t)
		}
		return parts
	}
	switch v := meta["names"].(type) {
	case []string:
		var parts []string
		for _, s := range v {
			parts = appendName(parts, s)
		}
		return strings.Join(parts, " · ")
	case []any:
		var parts []string
		for _, x := range v {
			s, ok := x.(string)
			if !ok {
				continue
			}
			parts = appendName(parts, s)
		}
		return strings.Join(parts, " · ")
	default:
		return ""
	}
}

// AuditResourceNameFromMeta picks a display name from audit meta for the resource type.
// SSH/exec logs often include the actor username; that must not become a workspace name.
func AuditResourceNameFromMeta(resourceType string, meta map[string]any) string {
	switch resourceType {
	case "project":
		return firstMetaString(meta, "project_name", "name")
	case "workspace":
		return firstMetaString(meta, "workspace_name")
	case "user":
		return firstMetaString(meta, "display_name", "username")
	case "membership":
		return firstMetaString(meta, "target_display_name", "target_username", "display_name", "username")
	case "node":
		return firstMetaString(meta, "node", "name")
	case "ingress":
		return firstMetaString(meta, "domain")
	case "tls_cert":
		if names := metaJoinedNames(meta); names != "" {
			return names
		}
		return firstMetaString(meta, "name")
	case "ingress_domain_zone":
		return firstMetaString(meta, "suffix", "display_name", "name")
	case "docker_registry":
		return firstMetaString(meta, "name", "server")
	default:
		return firstMetaString(meta, "project_name", "workspace_name", "name", "domain", "suffix", "server")
	}
}

type Plan struct {
	Name      string `json:"name"`
	CPUMilli  int64  `json:"cpu_milli"`
	MemBytes  int64  `json:"mem_bytes"`
	DiskBytes int64  `json:"disk_bytes"`
}

func Plans() map[string]Plan {
	const Mi = int64(1024 * 1024)
	const Gi = 1024 * Mi
	return map[string]Plan{
		"nano":   {Name: "nano", CPUMilli: 500, MemBytes: 256 * Mi, DiskBytes: 5 * Gi},
		"small":  {Name: "small", CPUMilli: 1000, MemBytes: 512 * Mi, DiskBytes: 5 * Gi},
		"2c2g":   {Name: "2c2g", CPUMilli: 2000, MemBytes: 2 * Gi, DiskBytes: 5 * Gi},
		"medium": {Name: "medium", CPUMilli: 2000, MemBytes: 1 * Gi, DiskBytes: 15 * Gi},
		"large":  {Name: "large", CPUMilli: 4000, MemBytes: 2 * Gi, DiskBytes: 20 * Gi},
		"xlarge": {Name: "xlarge", CPUMilli: 6000, MemBytes: 3 * Gi, DiskBytes: 30 * Gi},
	}
}

func PlanList() []Plan {
	m := Plans()
	out := make([]Plan, 0, len(m))
	for _, p := range m {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CPUMilli != out[j].CPUMilli {
			return out[i].CPUMilli < out[j].CPUMilli
		}
		if out[i].MemBytes != out[j].MemBytes {
			return out[i].MemBytes < out[j].MemBytes
		}
		return out[i].Name < out[j].Name
	})
	return out
}

const (
	MinCPUMilli  int64 = 100
	MinMemBytes  int64 = 64 * 1024 * 1024
	MinDiskBytes int64 = 1024 * 1024 * 1024
	MaxCPUMilli  int64 = 32_000
	MaxMemBytes  int64 = 64 * 1024 * 1024 * 1024
	MaxDiskBytes int64 = 500 * 1024 * 1024 * 1024
)

func ValidSpec(cpu, mem, disk int64) bool {
	return cpu >= MinCPUMilli && cpu <= MaxCPUMilli &&
		mem >= MinMemBytes && mem <= MaxMemBytes &&
		disk >= MinDiskBytes && disk <= MaxDiskBytes
}

func ResolveSpec(planName string, cpu, mem, disk int64) (Plan, error) {
	if cpu > 0 || mem > 0 || disk > 0 {
		if !ValidSpec(cpu, mem, disk) {
			return Plan{}, fmt.Errorf("invalid spec")
		}
		if p, ok := Plans()[planName]; ok && p.CPUMilli == cpu && p.MemBytes == mem && p.DiskBytes == disk {
			return p, nil
		}
		return Plan{Name: "custom", CPUMilli: cpu, MemBytes: mem, DiskBytes: disk}, nil
	}
	p, ok := Plans()[planName]
	if !ok {
		return Plan{}, fmt.Errorf("unknown plan")
	}
	return p, nil
}

func (w Workspace) Spec() Plan {
	if w.CPUMilli > 0 && w.MemBytes > 0 && w.DiskBytes > 0 {
		name := w.Plan
		if name == "" {
			name = "custom"
		}
		return Plan{Name: name, CPUMilli: w.CPUMilli, MemBytes: w.MemBytes, DiskBytes: w.DiskBytes}
	}
	if p, ok := Plans()[w.Plan]; ok {
		return p
	}
	return Plan{Name: w.Plan}
}

func (w Workspace) HasPendingResize() bool {
	return w.ResizeStatus == ResizePending
}

func (w Workspace) ApplySpec(p Plan) Workspace {
	w.Plan = p.Name
	w.CPUMilli = p.CPUMilli
	w.MemBytes = p.MemBytes
	w.DiskBytes = p.DiskBytes
	return w
}

func RoleRank(role string) int {
	switch role {
	case RoleOwner:
		return 40
	case RoleAdmin:
		return 30
	case RoleDeveloper:
		return 20
	case RoleViewer:
		return 10
	default:
		return 0
	}
}

// CanSSHRole is legacy role-only check; prefer authz.CanSSHSession with membership.SSHAccess.
func CanSSHRole(role string) bool {
	return RoleRank(role) >= RoleRank(RoleDeveloper)
}

func CanSSH(role string) bool {
	return CanSSHRole(role)
}

func ValidSSHAccess(a string) bool {
	switch a {
	case SSHAccessNone, SSHAccessPending, SSHAccessGranted, SSHAccessRevoked, "":
		return true
	default:
		return false
	}
}

func ValidSSHMode(m string) bool {
	switch m {
	case SSHModeReadWrite, SSHModeReadOnly, "":
		return true
	default:
		return false
	}
}

// ProvisioningLive is true only while an in-flight Launch may still commit.
// Destroy / reject / fail must win over a late provision result.
func ProvisioningLive(status string) bool {
	return status == WSProvisioning
}

// DestroyReviewInFlight is true after destroy was requested and before
// platform 终审 actually destroys (or rejects) the instance.
func DestroyReviewInFlight(status string) bool {
	return status == WSDestroyRequested || status == WSDestroyPendingPlatform
}

// WorkspaceClosed is true once start/stop must not rewrite status
// (destroy review in flight, destroy executing, or already gone).
// SSH/exec still use WorkspaceConnectable: pending review does not take
// the instance offline.
func WorkspaceClosed(status string) bool {
	switch status {
	case WSDestroyed, WSDestroying, WSDestroyRequested, WSDestroyPendingPlatform, WSRejected:
		return true
	default:
		return false
	}
}

// WorkspaceConnectable is true while members may still SSH / exec.
// destroy_requested and destroy_pending_platform keep the guest running
// until platform actually destroys it (or rejects and restores).
func WorkspaceConnectable(status string) bool {
	switch status {
	case WSRunning, WSDegraded, WSSuspended, WSDestroyRequested, WSDestroyPendingPlatform:
		return true
	default:
		return false
	}
}

// WorkspaceInstanceLive is true while the guest is expected to still answer SSH
// without a wake-from-suspend. Used by bastion routing and exec probes.
func WorkspaceInstanceLive(status string) bool {
	switch status {
	case WSRunning, WSDegraded, WSDestroyRequested, WSDestroyPendingPlatform:
		return true
	default:
		return false
	}
}

func ValidWorkspaceStatus(s string) bool {
	switch s {
	case WSRequested, WSProvisioning, WSRunning, WSStopped, WSFailed, WSRejected,
		WSDestroyRequested, WSDestroyPendingPlatform, WSDestroying, WSDestroyed,
		WSNodeLost, WSDegraded, WSSuspended:
		return true
	default:
		return false
	}
}

func DefaultSSHAccessForRole(role string) string {
	if RoleRank(role) >= RoleRank(RoleAdmin) {
		return SSHAccessGranted
	}
	return SSHAccessNone
}

func DefaultSSHModeForRole(role string) string {
	if RoleRank(role) >= RoleRank(RoleAdmin) {
		return SSHModeReadWrite
	}
	return SSHModeReadWrite
}

func NormalizeMembershipSSH(m *Membership) {
	if m.SSHAccess == "" {
		m.SSHAccess = DefaultSSHAccessForRole(m.Role)
	}
	if m.SSHMode == "" {
		m.SSHMode = DefaultSSHModeForRole(m.Role)
	}
	if m.SSHAccess != SSHAccessGranted {
		m.SSHMode = SSHModeReadWrite
	}
}

func CanMutateWorkspace(role string) bool {
	return RoleRank(role) >= RoleRank(RoleDeveloper)
}

func NormalizeRuntime(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", RuntimeContainer, "incus", "docker", "docker+ssh":
		return RuntimeContainer
	case RuntimeK8s, "kubernetes", "k3s":
		return RuntimeK8s
	default:
		return ""
	}
}

func IsK8sRuntime(runtime string) bool {
	return NormalizeRuntime(runtime) == RuntimeK8s
}

func RuntimeLabel(runtime string) string {
	if IsK8sRuntime(runtime) {
		return "Kubernetes"
	}
	return "Docker + SSH"
}

func NodeSupportsK8s(tags []string) bool {
	for _, raw := range tags {
		t := strings.ToLower(strings.TrimSpace(raw))
		switch t {
		case "k3s", "k8s", "kubernetes", "both", "runtime=k3s", "runtime=k8s", "runtime=both":
			return true
		}
	}
	return false
}

func CanManageMembers(role string) bool {
	return RoleRank(role) >= RoleRank(RoleAdmin)
}

func CanApproveWorkspace(role string) bool {
	return RoleRank(role) >= RoleRank(RoleAdmin)
}

func ValidMachineType(t string) bool {
	switch t {
	case "", MachineTypeCloud, MachineTypeSelf, MachineTypeCustomer:
		return true
	default:
		return false
	}
}

func MachineTypeLabel(t string) string {
	switch t {
	case MachineTypeCloud:
		return "云服务"
	case MachineTypeSelf:
		return "自建实验室"
	case MachineTypeCustomer:
		return "客户主机"
	default:
		return t
	}
}

// NormalizeNodeTags trims, dedupes, lowercases; max 16 tags, 32 chars each.
func NormalizeNodeTags(tags []string) []string {
	seen := make(map[string]struct{}, len(tags))
	out := make([]string, 0, len(tags))
	for _, raw := range tags {
		t := strings.TrimSpace(strings.ToLower(raw))
		if t == "" || len(t) > 32 {
			continue
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
		if len(out) >= 16 {
			break
		}
	}
	return out
}

type Invitation struct {
	ID         uuid.UUID  `json:"id"`
	ProjectID  uuid.UUID  `json:"project_id"`
	Email      string     `json:"email"`
	Role       string     `json:"role"`
	Token      string     `json:"token"`
	ExpiresAt  time.Time  `json:"expires_at"`
	AcceptedAt *time.Time `json:"accepted_at,omitempty"`
}

type RefreshSession struct {
	ID          uuid.UUID
	UserID      uuid.UUID
	Hash        string
	Fingerprint string
	ExpiresAt   time.Time
}

const (
	IngressNocache         = "nocache"
	IngressTransparent     = "transparent"
	IngressCache           = "cache"
	IngressActive          = "active"
	IngressPendingDNS      = "pending_dns"
	IngressPendingApproval = "pending_approval"
	IngressRejected        = "rejected"

	IngressTierShared = "shared"
	IngressTierCustom = "custom"

	IngressVerifyNone  = "none"
	IngressVerifyCNAME = "cname"

	// Per-route edge TLS status for custom domains.
	IngressTLSNone    = ""
	IngressTLSPending = "pending"
	IngressTLSIssued  = "issued"
	IngressTLSFailed  = "failed"
	IngressTLSSkipped = "skipped" // edge provider has no auto HTTPS (dev / noop)
)

// IngressDomainZone — 平台配置的域名后缀（泛域名根）。
type IngressDomainZone struct {
	ID                uuid.UUID `json:"id"`
	Suffix            string    `json:"suffix"`
	DisplayName       string    `json:"display_name"`
	RequireApproval   bool      `json:"require_approval"`
	Enabled           bool      `json:"enabled"`
	AllowRandom       bool      `json:"allow_random"`
	AllowCustomPrefix bool      `json:"allow_custom_prefix"`
	SortOrder         int       `json:"sort_order"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

type IngressRoute struct {
	ID              uuid.UUID  `json:"id"`
	WorkspaceID     uuid.UUID  `json:"workspace_id"`
	ProjectID       uuid.UUID  `json:"project_id"`
	Domain          string     `json:"domain"`
	Path            string     `json:"path"`
	Port            int        `json:"port"`
	HostPort        int        `json:"host_port,omitempty"`
	Preset          string     `json:"preset"`
	ExtraNginx      string     `json:"extra_nginx,omitempty"`
	Status          string     `json:"status"`
	DomainTier      string     `json:"domain_tier,omitempty"`
	ZoneID          *uuid.UUID `json:"zone_id,omitempty"`
	Prefix          string     `json:"prefix,omitempty"`
	ApplicantUserID uuid.UUID  `json:"applicant_user_id,omitempty"`
	ReviewedBy      *uuid.UUID `json:"reviewed_by,omitempty"`
	ReviewedAt      *time.Time `json:"reviewed_at,omitempty"`
	RejectReason    string     `json:"reject_reason,omitempty"`
	NginxPreview    string     `json:"nginx_preview,omitempty"`
	DNSHint         string     `json:"dns_hint,omitempty"`
	FabricHost      string     `json:"fabric_host,omitempty"`
	FabricHTTP      string     `json:"fabric_http,omitempty"`
	FabricDNS       string     `json:"fabric_dns,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`

	// Custom-domain ownership via CNAME (VerifyKind=cname).
	VerifyKind   string     `json:"verify_kind,omitempty"`
	DNSCheckedAt *time.Time `json:"dns_checked_at,omitempty"`
	DNSError     string     `json:"dns_error,omitempty"`
	DNSCode      string     `json:"dns_code,omitempty"`
	TLSStatus    string     `json:"tls_status,omitempty"`
	TLSError     string     `json:"tls_error,omitempty"`
	// Response-only: what the user must add at their DNS provider.
	CNAMETarget string `json:"cname_target,omitempty"`
	RecordHost  string `json:"record_host,omitempty"`
	RecordZone  string `json:"record_zone,omitempty"`
}

// PublicSiteURL is the address a person can open. Empty when the route is not live yet.
// Platform subdomains use HTTPS. A user-owned domain follows its certificate phase.
func PublicSiteURL(r IngressRoute) string {
	host := strings.ToLower(strings.TrimSpace(r.Domain))
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimPrefix(host, "http://")
	host = strings.TrimSuffix(host, ".")
	if i := strings.Index(host, "/"); i >= 0 {
		host = host[:i]
	}
	if host == "" || r.Status != IngressActive {
		return ""
	}
	if r.VerifyKind == IngressVerifyCNAME {
		if strings.TrimSpace(r.DNSError) != "" {
			return ""
		}
		switch r.TLSStatus {
		case IngressTLSIssued:
			return "https://" + host
		case IngressTLSPending, IngressTLSFailed:
			return ""
		default:
			return "http://" + host
		}
	}
	return "https://" + host
}

// AgentTokenPrefix is the public bearer / pack-URL prefix. Same secret is used
// to fetch the Cursor pack (no header) and to call the API as that user.
const AgentTokenPrefix = "haagt_"

// AgentToken is a long-lived personal token. One active row per user.
// The raw Token is stored so the console can re-copy the pack URL.
type AgentToken struct {
	ID         uuid.UUID  `json:"id"`
	UserID     uuid.UUID  `json:"user_id"`
	Token      string     `json:"-"`
	Prefix     string     `json:"prefix"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

const (
	TLSPending  = "pending"
	TLSIssued   = "issued"
	TLSRenewing = "renewing"
	TLSFailed   = "failed"
)

// TLSCert is a platform-managed HTTPS certificate (typically a shared-zone wildcard).
type TLSCert struct {
	ID           uuid.UUID  `json:"id"`
	Name         string     `json:"name"`
	Names        []string   `json:"names"`
	ZoneID       *uuid.UUID `json:"zone_id,omitempty"`
	AutoRenew    bool       `json:"auto_renew"`
	Status       string     `json:"status"`
	NotBefore    *time.Time `json:"not_before,omitempty"`
	NotAfter     *time.Time `json:"not_after,omitempty"`
	Issuer       string     `json:"issuer,omitempty"`
	CertPEM      string     `json:"-"`
	KeyPEM       string     `json:"-"`
	LastError    string     `json:"last_error,omitempty"`
	LastIssuedAt *time.Time `json:"last_issued_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

func (c TLSCert) Public() TLSCert {
	c.CertPEM = ""
	c.KeyPEM = ""
	return c
}

func (c TLSCert) NeedsRenew(now time.Time, window time.Duration) bool {
	if !c.AutoRenew {
		return false
	}
	if c.Status != TLSIssued || c.NotAfter == nil {
		return c.Status == TLSPending || c.Status == TLSFailed || c.CertPEM == ""
	}
	return !now.Before(c.NotAfter.Add(-window))
}

type ACMEAccount struct {
	Directory string
	Email     string
	KeyPEM    string
	URL       string
	UpdatedAt time.Time
}
