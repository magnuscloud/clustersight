// Package inspect collects read-only views of cluster state.
//
// Every function in this package only issues GET/LIST calls against the
// Kubernetes API. Write operations belong to the future remediation module
// and must always go through an explicit approval workflow.
package inspect

import "time"

// Status is a coarse traffic-light classification used across all views.
type Status string

const (
	StatusHealthy  Status = "Healthy"
	StatusWarning  Status = "Warning"
	StatusCritical Status = "Critical"
	StatusUnknown  Status = "Unknown"
)

// worse returns the more severe of two statuses.
func worse(a, b Status) Status {
	rank := map[Status]int{StatusHealthy: 0, StatusUnknown: 1, StatusWarning: 2, StatusCritical: 3}
	if rank[b] > rank[a] {
		return b
	}
	return a
}

// ClusterHealth is the top-level summary shown on the dashboard and by
// `kvista health`.
type ClusterHealth struct {
	Context       string            `json:"context"`
	Server        string            `json:"server"`
	Version       string            `json:"version"`
	Status        Status            `json:"status"`
	GeneratedAt   time.Time         `json:"generatedAt"`
	Nodes         NodeSummary       `json:"nodes"`
	Pods          PodSummary        `json:"pods"`
	Deployments   DeploymentSummary `json:"deployments"`
	Namespaces    []NamespaceHealth `json:"namespaces"`
	Jobs          JobSummary        `json:"jobs"`
	Volumes       VolumeSummary     `json:"volumes"`
	WarningEvents int               `json:"warningEvents"`
	Findings      []Finding         `json:"findings"`
	// Groups are the findings grouped by shared root cause, highest
	// impact first; the first ten are what to fix first.
	Groups []FindingGroup `json:"groups"`
	// EnvRule says how production was told from non-production.
	EnvRule string `json:"envRule,omitempty"`
	// Unreadable lists what K-Vista had no permission to read (RBAC); the
	// rest of the assessment still ran.
	Unreadable []string `json:"unreadable,omitempty"`
}

// JobSummary counts Jobs and CronJobs.
type JobSummary struct {
	Total             int `json:"total"`
	Active            int `json:"active"`
	Succeeded         int `json:"succeeded"`
	Failed            int `json:"failed"`
	CronJobs          int `json:"cronJobs"`
	SuspendedCronJobs int `json:"suspendedCronJobs"`
}

// VolumeSummary counts PersistentVolumeClaims.
type VolumeSummary struct {
	Total   int `json:"total"`
	Bound   int `json:"bound"`
	Pending int `json:"pending"`
	Lost    int `json:"lost"`
}

// Finding is a single observation that explains why something is not
// healthy. Phase 2 diagnostics will build on this structure.
type Finding struct {
	Severity Status `json:"severity"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Message  string `json:"message"`
	// Reason is the short machine reason (CrashLoopBackOff, OOMKilled,
	// Unschedulable, BackoffLimitExceeded, ProvisioningFailed, ...).
	Reason string `json:"reason,omitempty"`
	// Evidence is what the finding is based on: the object's recent
	// Warning events, newest first ("Reason (×count): message").
	Evidence []string `json:"evidence,omitempty"`
	// Namespace is the object's namespace ("" for nodes and the cluster).
	Namespace string `json:"namespace,omitempty"`
	// Env is prod, nonprod or "" when it can't be told (triage.EnvRule).
	Env string `json:"env,omitempty"`
	// System says the object is in a platform namespace (kube-*, *-system).
	System bool `json:"system,omitempty"`
	// Stale says the finding is an old failure nothing waits on, such as a
	// Job that failed more than a week ago; it ranks low and does not set
	// the cluster's status.
	Stale bool `json:"stale,omitempty"`
	// Impact ranks the finding from 0 to 100 by severity, environment,
	// kind of problem and age; findings are sorted by it.
	Impact int `json:"impact"`
	// Group is the key of the FindingGroup the finding belongs to.
	Group string `json:"group,omitempty"`
	// Since is when the problem began, read from the cluster's own
	// timestamps (a condition's lastTransitionTime, a container's finish,
	// the object's creation, an event's first time); nil when the server
	// records none. K-Vista keeps no history of its own.
	Since *time.Time `json:"since,omitempty"`
	// SinceFrom says which timestamp Since came from, in words.
	SinceFrom string `json:"sinceFrom,omitempty"`
	// SinceAtLeast says the problem may be older than Since: the time comes
	// from events, which the API server keeps for about an hour by default,
	// or from the oldest object the cluster still keeps.
	SinceAtLeast bool `json:"sinceAtLeast,omitempty"`
}

type NodeSummary struct {
	Total    int `json:"total"`
	Ready    int `json:"ready"`
	NotReady int `json:"notReady"`
	Pressure int `json:"pressure"`
	Cordoned int `json:"cordoned"`
}

type PodSummary struct {
	Total     int `json:"total"`
	Running   int `json:"running"`
	Pending   int `json:"pending"`
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
	Unhealthy int `json:"unhealthy"`
	Restarts  int `json:"restarts"`
}

type DeploymentSummary struct {
	Total       int `json:"total"`
	Available   int `json:"available"`
	Degraded    int `json:"degraded"`
	Unavailable int `json:"unavailable"`
}

// NamespaceHealth rolls up pod and deployment state per namespace.
type NamespaceHealth struct {
	Name               string `json:"name"`
	Status             Status `json:"status"`
	Pods               int    `json:"pods"`
	UnhealthyPods      int    `json:"unhealthyPods"`
	Deployments        int    `json:"deployments"`
	UnavailableDeploys int    `json:"unavailableDeployments"`
}

// NodeInfo describes a single node.
type NodeInfo struct {
	Name           string            `json:"name"`
	Status         Status            `json:"status"`
	Ready          bool              `json:"ready"`
	Roles          []string          `json:"roles"`
	Unschedulable  bool              `json:"unschedulable"`
	Conditions     []string          `json:"conditions"` // active pressure conditions
	KubeletVersion string            `json:"kubeletVersion"`
	OSImage        string            `json:"osImage"`
	InternalIP     string            `json:"internalIP"`
	CPUCapacity    string            `json:"cpuCapacity"`
	MemoryCapacity string            `json:"memoryCapacity"`
	CPUAllocatable string            `json:"cpuAllocatable"`
	MemAllocatable string            `json:"memoryAllocatable"`
	PodCount       int               `json:"podCount"`
	Labels         map[string]string `json:"labels,omitempty"`
	CreatedAt      time.Time         `json:"createdAt"`
	// since is when each condition last changed, for issue age.
	since map[string]Since
}

// JobInfo describes a Job (used for health; failed Job pods roll up here).
type JobInfo struct {
	Namespace string    `json:"namespace"`
	Name      string    `json:"name"`
	Status    Status    `json:"status"`
	CronJob   string    `json:"cronJob,omitempty"`
	Active    int32     `json:"active"`
	Succeeded int32     `json:"succeeded"`
	Failed    int32     `json:"failed"`
	Complete  bool      `json:"complete"`
	Reason    string    `json:"reason,omitempty"`
	Message   string    `json:"message,omitempty"`
	Suspended bool      `json:"suspended,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// PodInfo describes a single pod.
type PodInfo struct {
	Namespace  string          `json:"namespace"`
	Name       string          `json:"name"`
	Status     Status          `json:"status"`
	Phase      string          `json:"phase"`
	Reason     string          `json:"reason"`            // most relevant waiting/terminated reason, e.g. CrashLoopBackOff
	Message    string          `json:"message,omitempty"` // why, in words: exit code, image, scheduling reason
	Ready      string          `json:"ready"`             // "1/2", or "-" once the pod has completed
	Restarts   int             `json:"restarts"`
	Node       string          `json:"node"`
	PodIP      string          `json:"podIP"`
	Owner      string          `json:"owner"`
	Containers []ContainerInfo `json:"containers"`
	CreatedAt  time.Time       `json:"createdAt"`
}

type ContainerInfo struct {
	Name         string `json:"name"`
	Image        string `json:"image"`
	Ready        bool   `json:"ready"`
	State        string `json:"state"`
	Reason       string `json:"reason,omitempty"`
	RestartCount int    `json:"restartCount"`
	LastReason   string `json:"lastTerminationReason,omitempty"`
	ExitCode     *int32 `json:"exitCode,omitempty"` // current or last termination
	Message      string `json:"message,omitempty"`  // waiting/terminated message from the kubelet
	MemoryLimit  string `json:"memoryLimit,omitempty"`
}

// DeploymentInfo describes a single deployment.
type DeploymentInfo struct {
	Namespace string    `json:"namespace"`
	Name      string    `json:"name"`
	Status    Status    `json:"status"`
	Desired   int32     `json:"desired"`
	Ready     int32     `json:"ready"`
	UpToDate  int32     `json:"upToDate"`
	Available int32     `json:"available"`
	Strategy  string    `json:"strategy"`
	Images    []string  `json:"images"`
	Message   string    `json:"message,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// since is when its problem began (DeploymentSince), for issue age.
	since Since
}

// EventInfo describes a Kubernetes event.
type EventInfo struct {
	Namespace string    `json:"namespace"`
	Type      string    `json:"type"`
	Reason    string    `json:"reason"`
	Object    string    `json:"object"` // Kind/name
	Message   string    `json:"message"`
	Count     int32     `json:"count"`
	Source    string    `json:"source"`
	LastSeen  time.Time `json:"lastSeen"`
	// FirstSeen is when the event first happened (firstTimestamp, or the
	// eventTime of a newer-style event).
	FirstSeen time.Time `json:"firstSeen,omitempty"`
}
