// Types mirror the JSON returned by the Go engine (internal/inspect/types.go).

export type Status = "Healthy" | "Warning" | "Critical" | "Unknown";

export interface Finding {
  severity: Status;
  kind: string;
  name: string;
  message: string;
  reason?: string;
  /** Recent Warning events for the object, newest first. */
  evidence?: string[];
  namespace?: string;
  /** prod, nonprod, or absent when it can't be told. */
  env?: Env;
  /** In a platform namespace (kube-*, *-system). */
  system?: boolean;
  /** An old failure nothing waits on; ranks low, does not set the status. */
  stale?: boolean;
  /** 0 to 100: severity, environment, kind of problem and age. */
  impact?: number;
  /** Key of the group it belongs to. */
  group?: string;
  /** When the problem began, from the server's own timestamps. */
  since?: string;
  /** Which timestamp that is. */
  sinceFrom?: string;
  /** The problem is at least this old (the record goes back no further). */
  sinceAtLeast?: boolean;
}

export type Env = "prod" | "nonprod" | "";

/** Health findings that share one root cause, or a single finding. */
export interface FindingGroup {
  key: string;
  title: string;
  severity: Status;
  impact: number;
  env?: Env;
  count: number;
  /** The members share a root cause (StorageClass, image, Secret...). */
  shared?: boolean;
  namespaces?: string[];
  /** Indexes into ClusterHealth.findings. */
  members: number[];
  system?: boolean;
  stale?: boolean;
  /** When the group's oldest problem began. */
  since?: string;
  sinceAtLeast?: boolean;
}

export interface NamespaceHealth {
  name: string;
  status: Status;
  pods: number;
  unhealthyPods: number;
  deployments: number;
  unavailableDeployments: number;
}

export interface ClusterHealth {
  context: string;
  server: string;
  version: string;
  status: Status;
  generatedAt: string;
  nodes: { total: number; ready: number; notReady: number; pressure: number; cordoned: number };
  pods: {
    total: number;
    running: number;
    pending: number;
    succeeded: number;
    failed: number;
    unhealthy: number;
    restarts: number;
  };
  deployments: { total: number; available: number; degraded: number; unavailable: number };
  namespaces: NamespaceHealth[];
  jobs?: { total: number; active: number; succeeded: number; failed: number; cronJobs: number; suspendedCronJobs: number };
  volumes?: { total: number; bound: number; pending: number; lost: number };
  warningEvents: number;
  findings: Finding[];
  /** Findings grouped by root cause, highest impact first. */
  groups?: FindingGroup[];
  /** How production was told from non-production. */
  envRule?: string;
  /** Resources K-Vista had no permission to read; not assessed. */
  unreadable?: string[];
}

export interface NodeInfo {
  name: string;
  status: Status;
  ready: boolean;
  roles: string[];
  unschedulable: boolean;
  conditions: string[];
  kubeletVersion: string;
  osImage: string;
  internalIP: string;
  cpuCapacity: string;
  memoryCapacity: string;
  cpuAllocatable: string;
  memoryAllocatable: string;
  podCount: number;
  createdAt: string;
}

export interface ContainerInfo {
  name: string;
  image: string;
  ready: boolean;
  state: string;
  reason?: string;
  restartCount: number;
  lastTerminationReason?: string;
}

export interface PodInfo {
  namespace: string;
  name: string;
  status: Status;
  phase: string;
  reason: string;
  /** Why, in words: exit code, image, scheduling reason. */
  message?: string;
  ready: string;
  restarts: number;
  node: string;
  podIP: string;
  owner: string;
  containers: ContainerInfo[];
  createdAt: string;
}

export interface DeploymentInfo {
  namespace: string;
  name: string;
  status: Status;
  desired: number;
  ready: number;
  upToDate: number;
  available: number;
  strategy: string;
  images: string[];
  message?: string;
  createdAt: string;
}

export interface EventInfo {
  namespace: string;
  type: string;
  reason: string;
  object: string;
  message: string;
  count: number;
  source: string;
  lastSeen: string;
}

export interface Info {
  name: string;
  /** K-Vista's version, e.g. "0.5.0" (shown at the top as v0.5.0). */
  version: string;
  /** The commit it was built from, when known. */
  commit?: string;
  readOnly: boolean;
  connected: boolean;
  live?: boolean;
  connectionError?: string;
  /** The context being connected right now (an SSM tunnel can take a few seconds). */
  connecting?: string;
  /** True when the local setup API (AWS sign-in, discovery) is available. */
  setup?: boolean;
  context?: string;
  /** Root-cause analysis is available. */
  rca?: boolean;
  /** "Explain this" (an AI summary) is configured. Hidden when false. */
  explain?: boolean;
  /** Networking, security and configuration assessments are available. */
  assess?: boolean;
  /** The multi-cluster view is available. */
  clusters?: boolean;
  /** FinOps cost estimates and savings are available. */
  finops?: boolean;
  /** The Namespaces view is available. */
  namespaces?: boolean;
  /** The resource explorer (any resource type, describe, YAML, logs) is available. */
  explore?: boolean;
  /** History charts (Prometheus) can be asked for. */
  charts?: boolean;
}

// ---- Setup: AWS SSO and EKS discovery -------------------------------------

export interface Tool {
  name: string;
  path?: string;
  version?: string;
  ok: boolean;
  need: string;
  hint?: string;
}

export interface SSOConfig {
  startUrl: string;
  region: string;
}

export interface DeviceAuth {
  userCode: string;
  verificationUri: string;
  verificationUriComplete: string;
  expiresAt: string;
}

export interface LoginJob {
  state: "idle" | "pending" | "done" | "error";
  device?: DeviceAuth;
  error?: string;
}

export interface DiscoveryProgress {
  phase: string;
  accountsDone: number;
  accountsTotal: number;
  clustersFound: number;
  currentAccount?: string;
  regionsScanned: number;
  problems: number;
  accountsWithEks: number;
}

export interface DiscoveryJob {
  state: "idle" | "running" | "done" | "error";
  progress: DiscoveryProgress;
  error?: string;
  startedAt?: string;
  finishedAt?: string;
}

export interface SetupStatus {
  /** Wayfinder client files K-Vista read, and the SSO they name. */
  wayfinder?: string[];
  suggestedSso?: SSOConfig;
  tools: Tool[] | null;
  sso: SSOConfig;
  signedIn: boolean;
  expiresAt?: string;
  /** none, valid, renewable (K-Vista renews it on use) or expired. */
  ssoState: "none" | "valid" | "renewable" | "expired";
  /** K-Vista renews the SSO token by itself until the session ends. */
  renews: boolean;
  /** Why a renewal could not reach AWS, if it could not. */
  renewError?: string;
  login: LoginJob;
  discovery: DiscoveryJob;
  paths: Record<string, string>;
  accounts: number;
  clusters: number;
  configured: number;
  scannedAt?: string;
  sts: STSAccount[];
}

/** An account signed in with pasted STS credentials (the keys never leave the server). */
export interface STSAccount {
  accountId: string;
  name: string;
  identity: string;
  expiresAt?: string;
  expired: boolean;
}

export interface Account {
  id: string;
  name: string;
  email?: string;
  roles: string[];
  role?: string;
  skip?: boolean;
  auth?: "sts";
  identity?: string;
}

export type Access = "direct" | "ssm" | "unreachable";

export interface Bastion {
  id: string;
  name?: string;
  state: string;
  privateIp?: string;
  vpcId?: string;
  sameVpc: boolean;
  ssm: string;
  reason: string;
  score: number;
}

export interface Cluster {
  id: string;
  accountId: string;
  accountName: string;
  role: string;
  region: string;
  name: string;
  version?: string;
  status?: string;
  endpoint?: string;
  publicAccess: boolean;
  privateAccess: boolean;
  publicCidrs?: string[];
  vpcId?: string;
  authMode?: string;
  accessEntry?: "found" | "missing" | "unknown";
  bastions?: Bastion[];
  recommended: Access;
  notes?: string[];
  access?: Access;
  bastion?: string;
  localPort?: number;
  context?: string;
  configured?: boolean;
}

export interface Problem {
  accountId?: string;
  region?: string;
  message: string;
}

export interface Inventory {
  sso: SSOConfig;
  regions?: string[];
  accounts?: Account[];
  clusters?: Cluster[];
  problems?: Problem[];
  scannedAt?: string;
  scannedAccounts?: number;
}

export interface Selection {
  id: string;
  access?: Access;
  bastion?: string;
}

export interface Configured {
  context: string;
  cluster: string;
  access: Access;
  bastion?: string;
  port?: number;
}

export interface ContextInfo {
  name: string;
  cluster: string;
  server: string;
  namespace?: string;
  current: boolean;
  source: "aws" | "kubeconfig" | "folder";
  /** The kubeconfig folder file it came from, for source "folder". */
  file?: string;
  /** Its name inside that file. */
  original?: string;
  access?: Access;
  account?: string;
  region?: string;
  bastion?: string;
  active: boolean;
  /** Connected now, or its last background check reached the API server. */
  authenticated?: boolean;
  /** Result of the last background connection check, when there is one. */
  check?: { state: "checking" | "ok" | "failed"; message?: string };
}

// ---- Root-cause analysis ---------------------------------------------------

export interface RCATarget {
  kind: string;
  namespace: string;
  name: string;
}

export type Confidence = "High" | "Medium" | "Low";

export interface Citation {
  /** log, previous-log, event, status, rollout or related */
  source: string;
  ref: string;
  text: string;
}

export interface Fix {
  title: string;
  detail?: string;
  command?: string;
}

export interface Cause {
  id: string;
  title: string;
  category: string;
  confidence: Confidence;
  explanation: string;
  citations: Citation[] | null;
  fixes: Fix[] | null;
}

export interface LogLine {
  n: number;
  text: string;
  repeat?: number;
}

export interface ContainerLog {
  container: string;
  previous: boolean;
  lines: number;
  errorLines: LogLine[];
  tail: string[];
  error?: string;
}

export interface PodEvidence {
  pod: PodInfo;
  logs: ContainerLog[];
  resources?: {
    container: string;
    cpuRequest?: string;
    memoryRequest?: string;
    cpuLimit?: string;
    memoryLimit?: string;
  }[];
}

export interface Revision {
  number: number;
  name: string;
  createdAt: string;
  images: string[];
  replicas: number;
  ready: number;
  changeCause?: string;
}

export interface Change {
  field: string;
  container?: string;
  key?: string;
  from: string;
  to: string;
}

export interface Rollout {
  current: Revision;
  previous?: Revision;
  history: Revision[];
  changes: Change[] | null;
}

export interface Related {
  services?: { name: string; namespace: string; ports: string; ready: number; notReady: number; selects: boolean }[];
  configMaps?: { name: string; exists: boolean; keys?: string[]; missingKeys?: string[]; updatedAt?: string }[];
  secrets?: { name: string; exists: boolean; readable: boolean; keys?: string[]; missingKeys?: string[] }[];
  claims?: { name: string; phase: string; storageClass?: string; volume?: string; conditions?: string[] }[];
  nodes?: NodeInfo[];
  hosts?: { host: string; port?: string; inCluster: boolean; service?: string; exists: boolean; ready: number }[];
  clusterDNS?: { name: string; namespace: string; ports: string; ready: number; notReady: number; selects: boolean };
}

export interface RCAReport {
  target: RCATarget;
  context?: string;
  generatedAt: string;
  status: Status;
  symptoms: string[];
  verdict: "healthy" | "found" | "unknown";
  summary: string;
  causes: Cause[];
  evidence: {
    workload?: { desired: number; ready: number; updated: number; available: number; conditions?: string[] };
    pods: PodEvidence[];
    events: EventInfo[];
    rollout?: Rollout;
    related: Related;
  };
  checked: string[];
  notes?: string[];
}

// ---- Assessments (networking, security, configuration) ---------------------

export type AssessArea = "network" | "security" | "config";
export type AssessSeverity = "High" | "Medium" | "Low";

export interface AssessResource {
  kind: string;
  namespace?: string;
  name: string;
}

export interface AssessFinding {
  check: string;
  area: AssessArea;
  severity: AssessSeverity;
  title: string;
  resource: AssessResource;
  message: string;
  evidence: string[];
  fix?: string;
  command?: string;
  /** The workload to diagnose when the finding is a symptom of a failure. */
  workload?: AssessResource;
  env?: Env;
  impact?: number;
}

/** Findings of one check in one namespace: one issue, fixed one way. */
export interface AssessGroup {
  key: string;
  check: string;
  area: AssessArea;
  title: string;
  severity: AssessSeverity;
  namespace?: string;
  env?: Env;
  impact: number;
  count: number;
  kinds: Record<string, number>;
  /** Indexes into AssessReport.findings. */
  members: number[];
}

export interface AssessCounts {
  high: number;
  medium: number;
  low: number;
}

export interface CheckResult {
  id: string;
  area: AssessArea;
  title: string;
  severity: AssessSeverity;
  why: string;
  failed: number;
  skipped?: string;
}

export interface AreaSummary {
  area: AssessArea;
  title: string;
  counts: AssessCounts;
  /** Groups (one check in one namespace) by worst severity. */
  issues?: AssessCounts;
  checks: number;
  passed: number;
}

export interface AssessReport {
  context: string;
  generatedAt: string;
  counts: AssessCounts;
  areas: AreaSummary[];
  checks: CheckResult[];
  findings: AssessFinding[];
  groups?: AssessGroup[];
  envRule?: string;
  issues?: AssessCounts;
  scanned: {
    namespaces: number;
    workloads: number;
    pods: number;
    services: number;
    ingresses: number;
    networkPolicies: number;
    roleBindings: number;
    resourceQuotas: number;
  };
  skippedNamespaces?: string[];
  unreadable?: string[];
  notes?: string[];
}

// ---- Multi-cluster view -----------------------------------------------------

export interface FleetCluster {
  context: string;
  source: string;
  /** The kubeconfig folder file it came from, for source "folder". */
  file?: string;
  access?: Access;
  account?: string;
  region?: string;
  server?: string;
  active: boolean;
  switchable: boolean;
  scanned: boolean;
  scannedAt?: string;
  durationMs?: number;
  error?: string;
  status?: Status;
  version?: string;
  nodes: { total: number; ready: number; notReady: number; pressure: number; cordoned: number };
  pods: { total: number; running: number; pending: number; failed: number; unhealthy: number; restarts: number };
  deployments: { total: number; available: number; degraded: number; unavailable: number };
  critical: number;
  warning: number;
  assessment: AssessCounts;
  areas?: Partial<Record<AssessArea, AssessCounts>>;
  top?: { severity: string; kind: string; text: string }[];
}

export interface FleetOverview {
  clusters: FleetCluster[];
  scanning?: boolean;
  totals: {
    clusters: number;
    scanned: number;
    unreachable: number;
    critical: number;
    warning: number;
    nodes: number;
    pods: number;
    assessment: AssessCounts;
  };
}

export interface ClusterCheck {
  context: string;
  state: "checking" | "ok" | "failed";
  message?: string;
  /** Sorts a failure, for the folder page's sign-in column. */
  reason?: "signin_expired" | "port_shared" | "tunnel_closed" | "unreachable" | "denied" | "no_tool" | "error";
  checkedAt?: string;
  tookMs?: number;
}

export interface SavedCluster {
  id: string;
  name: string;
  accountId: string;
  accountName: string;
  region: string;
  context: string;
  access: Access;
  bastion?: string;
  version?: string;
  bastions?: Bastion[];
  bastionPinned?: boolean;
  bastionName?: string;
  check?: ClusterCheck;
}

export interface ClusterList {
  saved: SavedCluster[];
  available: SavedCluster[];
  /**
   * The kubeconfig folder while it is the only source of clusters; saved
   * and available are empty then.
   */
  folder?: string;
}

// ---- Namespaces -------------------------------------------------------------

export interface NamespaceInfo {
  name: string;
  phase: string;
  status: Status;
  createdAt: string;
  pods: number;
  runningPods: number;
  unhealthyPods: number;
  workloads: number;
  unhealthyWorkloads: number;
  services: number;
  warningEvents: number;
  /** Health findings in this namespace. */
  findings: number;
}

export interface WorkloadInfo {
  kind: string;
  name: string;
  status: Status;
  ready: string;
  images: string[];
  message?: string;
  createdAt: string;
}

export interface ServiceInfo {
  name: string;
  type: string;
  clusterIP: string;
  ports: string[];
  selector?: string;
  readyEndpoints: number;
  notReadyEndpoints: number;
  createdAt: string;
}

export interface QuotaInfo {
  name: string;
  status: Status;
  usage: { resource: string; used: string; hard: string; percent: number }[];
}

export interface LimitRangeInfo {
  name: string;
  limits: {
    type: string;
    default?: string;
    defaultRequest?: string;
    min?: string;
    max?: string;
  }[];
}

export interface NamespaceDetail extends NamespaceInfo {
  labels?: Record<string, string>;
  workloadList: WorkloadInfo[];
  podList: PodInfo[];
  serviceList: ServiceInfo[];
  events: EventInfo[];
  quotas: QuotaInfo[];
  limitRanges: LimitRangeInfo[];
  findingList: Finding[];
  unreadable?: string[];
}

// ---- Resource explorer ----

/** One kind of object the cluster serves (built-in or custom). */
export interface ResourceType {
  /** URL name, kubectl style: "pods", "deployments.apps". */
  id: string;
  group: string;
  version: string;
  kind: string;
  resource: string;
  singular?: string;
  shortNames?: string[];
  namespaced: boolean;
  /** From a CRD or an aggregated API rather than Kubernetes itself. */
  custom: boolean;
}

export interface ExploreColumn {
  name: string;
  type?: string;
  /** 0 is shown by default; higher is a "wide" column. */
  priority?: number;
}

export interface ExploreRow {
  name: string;
  namespace?: string;
  cells: unknown[];
}

export interface ExploreTable {
  type: ResourceType;
  columns: ExploreColumn[];
  rows: ExploreRow[];
  continue?: string;
  remaining?: number;
  scanned: number;
}

export interface KV {
  key: string;
  value: string;
}

export interface DescribeSection {
  title: string;
  rows: KV[];
}

export interface DescribeContainer {
  name: string;
  image: string;
  init?: boolean;
  ready: boolean;
  state?: string;
  reason?: string;
  restarts: number;
  lastTermination?: string;
  ports?: string;
  resources?: string;
}

export interface DescribeCondition {
  type: string;
  status: string;
  reason?: string;
  message?: string;
  since?: string;
}

export interface DescribeEvent {
  type: string;
  reason: string;
  message: string;
  count: number;
  source?: string;
  lastSeen: string;
}

export interface Description {
  type: ResourceType;
  name: string;
  namespace?: string;
  apiVersion: string;
  createdAt?: string;
  summary: KV[];
  sections?: DescribeSection[];
  labels?: Record<string, string>;
  annotations?: Record<string, string>;
  owners?: { kind: string; name: string; controller?: boolean }[];
  conditions?: DescribeCondition[];
  containers?: DescribeContainer[];
  related?: {
    typeId: string;
    kind: string;
    namespace?: string;
    name: string;
    status?: string;
  }[];
  events: DescribeEvent[];
  eventsError?: string;
  masked?: boolean;
}

// ---- Namespace tabs (loaded lazily, one request each) ----------------------

export interface ConfigItem {
  name: string;
  type?: string;
  keys: string[];
  bytes: number;
  usedBy: string[];
  immutable?: boolean;
  createdAt: string;
}
export interface NamespaceConfig {
  configMaps: ConfigItem[];
  secrets: ConfigItem[];
  unreadable?: string[];
}
export interface IngressInfo {
  name: string;
  class?: string;
  hosts: string[];
  rules: string[];
  tls: string[];
  address: string[];
  warnings?: string[];
  createdAt: string;
}
export interface NetworkPolicyInfo {
  name: string;
  podSelector: string;
  types: string[];
  ingressRules: number;
  egressRules: number;
  createdAt: string;
}
export interface NamespaceNetwork {
  ingresses: IngressInfo[];
  policies: NetworkPolicyInfo[];
  unreadable?: string[];
}
export interface VolumeClaimInfo {
  name: string;
  status: Status;
  phase: string;
  storageClass?: string;
  capacity?: string;
  requested?: string;
  accessModes: string[];
  volume?: string;
  reclaimPolicy?: string;
  source?: string;
  usedBy: string[];
  createdAt: string;
}
export interface NamespaceStorage {
  claims: VolumeClaimInfo[];
  unreadable?: string[];
}
export interface BindingInfo {
  name: string;
  scope: "namespace" | "cluster";
  role: string;
  subjects: string[];
  createdAt: string;
}
export interface NamespaceAccess {
  bindings: BindingInfo[];
  serviceAccounts: string[];
  unreadable?: string[];
}
export interface UsageRow {
  pod: string;
  container: string;
  cpuMilli: number;
  memBytes: number;
  cpuRequestMilli: number;
  cpuLimitMilli: number;
  memRequestBytes: number;
  memLimitBytes: number;
  notes: string[];
}
export interface NamespaceUsage {
  available: boolean;
  reason?: string;
  rows: UsageRow[];
  totalCpuMilli: number;
  totalMemBytes: number;
}

// ---- FinOps ---------------------------------------------------------------

export interface FinOpsSettings {
  discountPercent: number;
  spotDiscountPercent: number;
  priceOverrides?: Record<string, number>;
}

export interface FinOpsSummary {
  total: number;
  compute: number;
  storage: number;
  loadBalancer: number;
  controlPlane: number;
  used: number;
  requestedIdle: number;
  unallocated: number;
  usageKnown: boolean;
  nodes: number;
  spotNodes: number;
  cpuAllocatable: number;
  cpuRequested: number;
  cpuUsed: number;
  memAllocatableGiB: number;
  memRequestedGiB: number;
  memUsedGiB: number;
  savingsTotal: number;
  savingsConservative: number;
  opportunities: number;
}

export interface FinOpsNamespace {
  name: string;
  total: number;
  compute: number;
  used: number;
  requestedIdle: number;
  storage: number;
  loadBalancer: number;
  pods: number;
  workloads: number;
  cpuRequested: number;
  cpuUsed: number;
  memRequestedGiB: number;
  memUsedGiB: number;
  efficiency: number;
  savings: number;
  sharePct: number;
}

export interface FinOpsWorkload {
  kind: string;
  namespace: string;
  name: string;
  replicas: number;
  compute: number;
  used: number;
  requestedIdle: number;
  storage: number;
  total: number;
  cpuRequested: number;
  cpuUsed: number;
  cpuP95: number;
  memRequestedGiB: number;
  memUsedGiB: number;
  memP95GiB: number;
  efficiency: number;
  savings: number;
  noRequests?: boolean;
}

export interface FinOpsKarpenter {
  found: boolean;
  consolidationPolicy?: string;
  consolidateAfter?: string;
  budgets?: string[];
  capacityTypes?: string[];
  archs?: string[];
  limits?: string;
  blocked?: string;
}

export interface FinOpsPool {
  name: string;
  provisioner: "karpenter" | "eks-managed" | "aks-pool" | "self-managed";
  nodes: number;
  spotNodes: number;
  monthly: number;
  unallocated: number;
  avgPacking: number;
  instanceTypes: string[];
  karpenter?: FinOpsKarpenter;
}

export interface FinOpsNode {
  name: string;
  group: string;
  provisioner: string;
  role: string;
  instanceType: string;
  arch?: string;
  zone?: string;
  spot: boolean;
  ready: boolean;
  hourlyPrice: number;
  listHourly: number;
  monthly: number;
  priceSource: string;
  estimated?: boolean;
  pods: number;
  cpuAllocatable: number;
  cpuRequested: number;
  cpuUsed: number;
  memAllocatableGiB: number;
  memRequestedGiB: number;
  memUsedGiB: number;
  packingPct: number;
  used: number;
  requestedIdle: number;
  unallocated: number;
  flags: string[];
}

export interface FinOpsVolume {
  namespace: string;
  name: string;
  sizeGiB: number;
  storageClass?: string;
  monthly: number;
  usedBy?: string;
  unused: boolean;
}

export interface FinOpsLB {
  namespace: string;
  name: string;
  monthly: number;
  endpoints: number;
  unused: boolean;
}

export type FinOpsRisk = "Low" | "Medium" | "High";

export interface FinOpsOpportunity {
  id: string;
  type: string;
  title: string;
  resource: { kind: string; namespace?: string; name: string };
  namespace?: string;
  monthlySavings: number;
  risk: FinOpsRisk;
  confidence: "High" | "Medium" | "Low";
  priority: "P1" | "P2" | "P3";
  score: number;
  message: string;
  evidence: string[];
  action: string;
  command?: string;
  caveats?: string[];
}

export interface FinOpsReport {
  context: string;
  provider: string;
  region?: string;
  generatedAt: string;
  currency: string;
  summary: FinOpsSummary;
  namespaces: FinOpsNamespace[];
  workloads: FinOpsWorkload[];
  nodes: FinOpsNode[];
  pools: FinOpsPool[];
  volumes: FinOpsVolume[];
  loadBalancers: FinOpsLB[];
  opportunities: FinOpsOpportunity[];
  settings: FinOpsSettings;
  pricing: { sources: string[]; disclaimer: string };
  usage: { available: boolean; source: string; window?: string; confidence: string; reason?: string };
  notes: string[];
}

// ---- Kubeconfig folder -----------------------------------------------------

export interface KubeconfigFolderFile {
  name: string;
  /** The names K-Vista gives the file's contexts. */
  contexts?: string[];
  /** Why the file is not used. */
  skipped?: string;
}

export interface KubeconfigFolderStatus {
  folder: string;
  /** flag (--kubeconfig-dir), env ($KVISTA_KUBECONFIG_DIR), saved or "". */
  source: "" | "flag" | "env" | "saved";
  editable: boolean;
  error?: string;
  files: KubeconfigFolderFile[];
  /** Wayfinder's kubeconfig folder, when it is on this machine. */
  wayfinder?: string;
  /** The --kubeconfig file used instead of the folder for this run. */
  overridden?: string;
  /** Sign-in state of each cluster in the folder, by its name in K-Vista. */
  clusters?: Record<string, FolderCluster>;
}

/** How a kubeconfig user signs in, read without running anything. */
export interface SigninInfo {
  method:
    | "aws-sso"
    | "aws-keys"
    | "aws-process"
    | "aws"
    | "azure"
    | "gcloud"
    | "exec"
    | "token"
    | "cert"
    | "other"
    | "none";
  /** The AWS profile the cluster's token is made with. */
  profile?: string;
  ssoSession?: string;
  /** When the AWS SSO sign-in's token ends. */
  validUntil?: string;
  /** The AWS CLI renews that token by itself until the SSO session ends. */
  renews?: boolean;
  /** An SSO profile with no sign-in saved on this machine. */
  notSignedIn?: boolean;
  note?: string;
}

export interface FolderCluster {
  /** K-Vista is connected to it now. */
  active?: boolean;
  check?: ClusterCheck;
  signin: SigninInfo;
  /**
   * Its API server is on this machine, as behind Wayfinder's SSM tunnel: it
   * answers only while that tunnel is open.
   */
  local?: boolean;
  /** K-Vista's last request to Wayfinder to open this cluster's tunnel. */
  tunnel?: TunnelJob;
}

/** A cluster in Wayfinder's client files. */
export interface WayfinderTarget {
  client: string;
  account: string;
  resource: string;
  type: string;
  /** Wayfinder needs a reason for every connection to it. */
  prod: boolean;
  env?: string;
}

/** A request to Wayfinder to open one cluster's tunnel. */
export interface TunnelJob {
  context: string;
  /** closed: its Wayfinder window was closed after the tunnel opened. */
  state: "opening" | "ready" | "failed" | "closed";
  message?: string;
  target: WayfinderTarget;
  started: string;
  port?: number;
  readyAt?: string;
}

/** How K-Vista runs Wayfinder on this machine. */
export interface WayfinderStatus {
  program?: {
    node: string;
    script: string;
    home: string;
    /** saved (on the folder page), env ($KVISTA_WAYFINDER) or running. */
    source: "saved" | "env" | "running";
  };
  error?: string;
  /** The wayfinder.cjs path saved on the folder page. */
  saved?: string;
}

/** K-Vista's own Azure sign-in (device code; the token stays in memory). */
export interface AzureDevice {
  userCode: string;
  verificationUri: string;
  message?: string;
  expiresAt: string;
}

export interface AzureSubscription {
  id: string;
  name: string;
  state?: string;
}

export interface AzureCluster {
  id: string;
  name: string;
  subscription: string;
  resourceGroup: string;
  location?: string;
  version?: string;
  server?: string;
  private?: boolean;
  running: boolean;
  entraAuth: boolean;
}

export interface AzureStatus {
  state: "signedOut" | "pending" | "signedIn" | "error";
  device?: AzureDevice;
  error?: string;
  tenant?: string;
  subscriptions: AzureSubscription[];
  clusters: AzureCluster[];
}

/** One thing that happened to a workload, from the "what changed" timeline. */
export interface TimelineEntry {
  at: string;
  end?: string;
  /** rollout, pod, event, node, config, condition, autoscaler, job, prometheus, cloudtrail, activitylog. */
  source: string;
  kind: "change" | "failure" | "recovery" | "info";
  object?: string;
  title: string;
  detail?: string;
  count?: number;
  actor?: string;
  /** A change shortly before the problem began. */
  suspect?: boolean;
}

export interface TimelineSource {
  name: string;
  label: string;
  state: "ok" | "empty" | "denied" | "unavailable" | "skipped";
  entries: number;
  note?: string;
}

/** A workload's history, read from the cluster and cloud on demand. */
export interface Timeline {
  target: { kind: string; namespace: string; name: string };
  context?: string;
  generatedAt: string;
  from: string;
  since?: string;
  sinceFrom?: string;
  sinceAtLeast?: boolean;
  summary: string;
  entries: TimelineEntry[];
  sources: TimelineSource[];
  notes?: string[];
}
