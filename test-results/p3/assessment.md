# Kurix assessment: kurix-p3

Generated 2026-12-10 02:51 UTC · 8 namespaces, 5 workloads, 10 Services, 1 Ingresses, 3 NetworkPolicies, 98 role bindings assessed

> **37 findings: 14 high, 12 medium, 11 low.**

| Area | Checks | High | Medium | Low |
| --- | --- | --- | --- | --- |
| Networking | 6 of 17 checks passed | 5 | 3 | 3 |
| Security and RBAC | 1 of 13 checks passed | 8 | 5 | 4 |
| Configuration | 0 of 7 checks passed | 1 | 4 | 4 |

System namespaces not assessed for workloads, policies and quotas: calico-system, kube-node-lease, kube-public, kube-system, tigera-operator.

## Networking

| Severity | Check | Resource | Finding |
| --- | --- | --- | --- |
| High | NET-01 | Service assess-lab/web-typo | Selector app=wbe matches no pod in namespace assess-lab, so the Service has no endpoints and every connection to it fails. |
| High | NET-03 | Service assess-lab/web-metrics | Port metrics (9113) targets the named port "metrics", which no selected pod declares, so it has no endpoints. |
| High | NET-08 | Ingress assess-lab/shop | Route shop.example.com/old points to Service legacy, which does not exist in assess-lab, so the controller answers 503. |
| High | NET-09 | Ingress assess-lab/shop | Route shop.example.com/m uses port 8080 of Service web, which the Service does not define. |
| High | NET-12 | Ingress assess-lab/shop | TLS Secret shop-tls-missing does not exist in assess-lab, so HTTPS for shop.example.com falls back to the controller's default certificate or fails. |
| Medium | NET-11 | Ingress assess-lab/shop | spec.ingressClassName is "nginx-missing" but no IngressClass of that name exists, so no controller serves this Ingress. |
| Medium | NET-15 | Namespace assess-lab | No NetworkPolicy exists in assess-lab, so its 4 pods accept traffic from any pod in the cluster. |
| Medium | NET-17 | Service assess-locked/billing | Every backend of this Service (1 pod) is selected by ingress policies with no allow rules (deny-all), so no client can reach it. |
| Low | NET-05 | Service assess-lab/web-public | The load balancer accepts traffic from any address on 80/TCP. |
| Low | NET-14 | Ingress assess-lab/shop | No ingress controller has published an address for this Ingress yet. |
| Low | NET-16 | NetworkPolicy assess-locked/allow-frontend | spec.podSelector app=frontend matches none of the 1 pod in assess-locked, so the policy has no effect. |

### NET-01 Service selector matches no pods: Service assess-lab/web-typo

> **Selector app=wbe matches no pod in namespace assess-lab, so the Service has no endpoints and every connection to it fails.**

Evidence:

- spec.selector: app=wbe
- Pods matching the selector in assess-lab: 0
- EndpointSlices: no ready endpoints
- values of "app" on pods in assess-lab: ci-runner, debug-tools, node-agent, web

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Make spec.selector match the labels of the pods that should serve it (or the pod template's labels).

```
kubectl get pods -n assess-lab --show-labels
```

### NET-03 Service target port not exposed by its pods: Service assess-lab/web-metrics

> **Port metrics (9113) targets the named port "metrics", which no selected pod declares, so it has no endpoints.**

Evidence:

- spec.ports[metrics (9113)].targetPort: metrics
- container ports declared by the selected pods: http=80

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Name the container port metrics or point targetPort at the port number the app listens on.

### NET-08 Ingress backend Service not found: Ingress assess-lab/shop

> **Route shop.example.com/old points to Service legacy, which does not exist in assess-lab, so the controller answers 503.**

Evidence:

- rule shop.example.com/old → service legacy port 80
- Service assess-lab/legacy: not found

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Create the Service or correct the backend name.

```
kubectl get svc -n assess-lab
```

### NET-09 Ingress backend port not on the Service: Ingress assess-lab/shop

> **Route shop.example.com/m uses port 8080 of Service web, which the Service does not define.**

Evidence:

- rule shop.example.com/m → service web port 8080
- Service ports (name:port): http:80

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Use one of the Service's port names or numbers.

### NET-12 Ingress TLS Secret not found: Ingress assess-lab/shop

> **TLS Secret shop-tls-missing does not exist in assess-lab, so HTTPS for shop.example.com falls back to the controller's default certificate or fails.**

Evidence:

- spec.tls.secretName: shop-tls-missing
- hosts: shop.example.com
- Secret assess-lab/shop-tls-missing: not found

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Create the certificate Secret (for example with cert-manager) or fix the name.

### NET-11 Ingress class not found: Ingress assess-lab/shop

> **spec.ingressClassName is "nginx-missing" but no IngressClass of that name exists, so no controller serves this Ingress.**

Evidence:

- spec.ingressClassName: nginx-missing
- IngressClasses: none

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Use one of the existing IngressClass names.

```
kubectl get ingressclass
```

### NET-15 Namespace has no NetworkPolicy: Namespace assess-lab

> **No NetworkPolicy exists in assess-lab, so its 4 pods accept traffic from any pod in the cluster.**

Evidence:

- NetworkPolicies in assess-lab: 0

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Add a default-deny ingress policy and allow only the traffic each app needs.

### NET-17 Service backends blocked by NetworkPolicy: Service assess-locked/billing

> **Every backend of this Service (1 pod) is selected by ingress policies with no allow rules (deny-all), so no client can reach it.**

Evidence:

- NetworkPolicies isolating the backends: deny-all
- ingress rules allowing traffic to them: 0
- (applies when the cluster's CNI enforces NetworkPolicy)

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Add a NetworkPolicy that allows ingress to these pods from their clients.

### NET-05 LoadBalancer open to every source address: Service assess-lab/web-public

> **The load balancer accepts traffic from any address on 80/TCP.**

Evidence:

- spec.type: LoadBalancer
- spec.loadBalancerSourceRanges: not set
- no internal load balancer annotation
- status.loadBalancer.ingress: 134.33.231.125

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): If it should not be public, add the internal annotation for your cloud, or restrict spec.loadBalancerSourceRanges to known CIDRs.

### NET-14 Ingress has no address: Ingress assess-lab/shop

> **No ingress controller has published an address for this Ingress yet.**

Evidence:

- status.loadBalancer.ingress: empty

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Check that a controller for its class is running.

### NET-16 NetworkPolicy selects no pods: NetworkPolicy assess-locked/allow-frontend

> **spec.podSelector app=frontend matches none of the 1 pod in assess-locked, so the policy has no effect.**

Evidence:

- spec.podSelector: app=frontend
- pods in assess-locked matching it: 0

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Fix the selector labels, or delete the unused policy.

## Security and RBAC

| Severity | Check | Resource | Finding |
| --- | --- | --- | --- |
| High | RBAC-01 | ClusterRoleBinding assess-lab-deployer-admin | cluster-admin is granted to ServiceAccount assess-lab/deployer. |
| High | RBAC-05 | ClusterRoleBinding assess-lab-everyone-view | ClusterRole view is granted cluster-wide to Group system:authenticated. |
| High | SEC-01 | Deployment assess-lab/debug-tools | 1 container runs privileged, with full access to the node's devices and kernel. |
| High | SEC-02 | DaemonSet assess-lab/node-agent | The pod shares the node's network and process namespace, so it can reach node-local services and see other workloads. |
| High | SEC-03 | DaemonSet assess-lab/node-agent | The pod mounts a sensitive part of the node's filesystem (root, system directories or the container runtime socket), which allows taking over the node. |
| High | SEC-04 | Deployment assess-lab/debug-tools | Containers add Linux capabilities that give node-level powers. |
| High | SEC-05 | Deployment assess-lab/debug-tools | The container process is configured to run as root. |
| High | SEC-08 | Deployment assess-lab/ci-runner | It runs as ServiceAccount deployer, which has cluster-admin through ClusterRoleBinding assess-lab-deployer-admin, and the token is mounted into every container. |
| Medium | RBAC-02 | RoleBinding assess-lab/wildcard | Role wildcard grants every verb on every resource in assess-lab to User jane@example.com. |
| Medium | RBAC-03 | ClusterRoleBinding assess-lab-ops-read | ClusterRole assess-lab-read-secrets lets Group assess-lab-ops read Secrets in every namespace. |
| Medium | SEC-06 | DaemonSet assess-lab/node-agent | Nothing stops agent from running as root: neither runAsNonRoot: true nor a non-zero runAsUser is set. |
| Medium | SEC-06 | Deployment assess-lab/ci-runner | Nothing stops runner from running as root: neither runAsNonRoot: true nor a non-zero runAsUser is set. |
| Medium | SEC-06 | Deployment assess-lab/web | Nothing stops web from running as root: neither runAsNonRoot: true nor a non-zero runAsUser is set. |
| Low | SEC-07 | DaemonSet assess-lab/node-agent | Containers lack parts of the Restricted Pod Security baseline. |
| Low | SEC-07 | Deployment assess-lab/ci-runner | Containers lack parts of the Restricted Pod Security baseline. |
| Low | SEC-07 | Deployment assess-lab/web | Containers lack parts of the Restricted Pod Security baseline. |
| Low | SEC-07 | Deployment assess-locked/billing | Containers lack parts of the Restricted Pod Security baseline. |

### RBAC-01 cluster-admin granted: ClusterRoleBinding assess-lab-deployer-admin

> **cluster-admin is granted to ServiceAccount assess-lab/deployer.**

Evidence:

- roleRef: ClusterRole cluster-admin
- subjects: ServiceAccount assess-lab/deployer

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Replace it with a role scoped to what the subject needs; keep cluster-admin for break-glass access.

```
kubectl get clusterrolebinding assess-lab-deployer-admin -o yaml
```

### RBAC-05 Access granted to anonymous or all users: ClusterRoleBinding assess-lab-everyone-view

> **ClusterRole view is granted cluster-wide to Group system:authenticated.**

Evidence:

- roleRef: ClusterRole view
- subjects: Group system:authenticated

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Bind the role to named users, groups or ServiceAccounts instead.

```
kubectl get clusterrolebinding assess-lab-everyone-view -o yaml
```

### SEC-01 Privileged container: Deployment assess-lab/debug-tools

> **1 container runs privileged, with full access to the node's devices and kernel.**

Evidence:

- spec.containers[debug].securityContext.privileged: true

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Remove privileged: true; grant only the specific capability the container needs.

### SEC-02 Pod shares host namespaces: DaemonSet assess-lab/node-agent

> **The pod shares the node's network and process namespace, so it can reach node-local services and see other workloads.**

Evidence:

- spec.hostNetwork: true
- spec.hostPID: true

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Remove the host namespace settings unless this is a node agent that needs them.

### SEC-03 hostPath volume: DaemonSet assess-lab/node-agent

> **The pod mounts a sensitive part of the node's filesystem (root, system directories or the container runtime socket), which allows taking over the node.**

Evidence:

- spec.volumes[root].hostPath.path: /

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Use a PersistentVolume, ConfigMap or emptyDir instead; if a node agent needs it, mount it read-only and as narrowly as possible.

### SEC-04 Dangerous Linux capabilities added: Deployment assess-lab/debug-tools

> **Containers add Linux capabilities that give node-level powers.**

Evidence:

- spec.containers[debug].securityContext.capabilities.add: SYS_ADMIN

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Drop ALL capabilities and add back only narrow ones (for example NET_BIND_SERVICE).

### SEC-05 Container runs as root (UID 0): Deployment assess-lab/debug-tools

> **The container process is configured to run as root.**

Evidence:

- spec.containers[debug].securityContext.runAsUser: 0

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Set runAsUser to a non-zero UID and runAsNonRoot: true (build the image with a non-root USER).

### SEC-08 Workload runs with cluster-admin rights: Deployment assess-lab/ci-runner

> **It runs as ServiceAccount deployer, which has cluster-admin through ClusterRoleBinding assess-lab-deployer-admin, and the token is mounted into every container.**

Evidence:

- spec.serviceAccountName: deployer
- automountServiceAccountToken: not false
- cluster-admin through ClusterRoleBinding assess-lab-deployer-admin

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Give the ServiceAccount a Role with only the permissions it needs, and set automountServiceAccountToken: false if it does not call the API.

### RBAC-02 Role grants wildcard access: RoleBinding assess-lab/wildcard

> **Role wildcard grants every verb on every resource in assess-lab to User jane@example.com.**

Evidence:

- roleRef: Role wildcard
- subjects: User jane@example.com
- rule: apiGroups=[*] resources=[*] verbs=[*]

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): List the specific resources and verbs the subject needs (or use the built-in admin/edit roles).

```
kubectl get rolebinding -n assess-lab wildcard -o yaml
```

### RBAC-03 Role can read Secrets cluster-wide: ClusterRoleBinding assess-lab-ops-read

> **ClusterRole assess-lab-read-secrets lets Group assess-lab-ops read Secrets in every namespace.**

Evidence:

- roleRef: ClusterRole assess-lab-read-secrets
- subjects: Group assess-lab-ops
- rule: apiGroups=[""] resources=[secrets,pods] verbs=[get,list,watch]

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Use a RoleBinding in the namespaces it needs, or restrict resourceNames.

```
kubectl get clusterrolebinding assess-lab-ops-read -o yaml
```

### SEC-06 Non-root not enforced: DaemonSet assess-lab/node-agent

> **Nothing stops agent from running as root: neither runAsNonRoot: true nor a non-zero runAsUser is set.**

Evidence:

- spec.securityContext.runAsNonRoot: not set
- containers' securityContext.runAsNonRoot / runAsUser: not set (agent)

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Set securityContext.runAsNonRoot: true and a non-zero runAsUser.

### SEC-06 Non-root not enforced: Deployment assess-lab/ci-runner

> **Nothing stops runner from running as root: neither runAsNonRoot: true nor a non-zero runAsUser is set.**

Evidence:

- spec.securityContext.runAsNonRoot: not set
- containers' securityContext.runAsNonRoot / runAsUser: not set (runner)

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Set securityContext.runAsNonRoot: true and a non-zero runAsUser.

### SEC-06 Non-root not enforced: Deployment assess-lab/web

> **Nothing stops web from running as root: neither runAsNonRoot: true nor a non-zero runAsUser is set.**

Evidence:

- spec.securityContext.runAsNonRoot: not set
- containers' securityContext.runAsNonRoot / runAsUser: not set (web)

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Set securityContext.runAsNonRoot: true and a non-zero runAsUser.

### SEC-07 Container hardening incomplete: DaemonSet assess-lab/node-agent

> **Containers lack parts of the Restricted Pod Security baseline.**

Evidence:

- container agent: missing allowPrivilegeEscalation: false, capabilities.drop: [ALL], readOnlyRootFilesystem: true, seccompProfile: RuntimeDefault

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Add a securityContext with allowPrivilegeEscalation: false, capabilities.drop: [ALL], readOnlyRootFilesystem: true and seccompProfile.type: RuntimeDefault.

### SEC-07 Container hardening incomplete: Deployment assess-lab/ci-runner

> **Containers lack parts of the Restricted Pod Security baseline.**

Evidence:

- container runner: missing allowPrivilegeEscalation: false, capabilities.drop: [ALL], readOnlyRootFilesystem: true, seccompProfile: RuntimeDefault

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Add a securityContext with allowPrivilegeEscalation: false, capabilities.drop: [ALL], readOnlyRootFilesystem: true and seccompProfile.type: RuntimeDefault.

### SEC-07 Container hardening incomplete: Deployment assess-lab/web

> **Containers lack parts of the Restricted Pod Security baseline.**

Evidence:

- container web: missing allowPrivilegeEscalation: false, capabilities.drop: [ALL], readOnlyRootFilesystem: true, seccompProfile: RuntimeDefault

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Add a securityContext with allowPrivilegeEscalation: false, capabilities.drop: [ALL], readOnlyRootFilesystem: true and seccompProfile.type: RuntimeDefault.

### SEC-07 Container hardening incomplete: Deployment assess-locked/billing

> **Containers lack parts of the Restricted Pod Security baseline.**

Evidence:

- container billing: missing readOnlyRootFilesystem: true

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Add a securityContext with allowPrivilegeEscalation: false, capabilities.drop: [ALL], readOnlyRootFilesystem: true and seccompProfile.type: RuntimeDefault.

## Configuration

| Severity | Check | Resource | Finding |
| --- | --- | --- | --- |
| High | CFG-06 | ResourceQuota assess-locked/pods | The quota is used up: new pods or objects that need pods are rejected in assess-locked. |
| Medium | CFG-01 | Deployment assess-lab/debug-tools | Containers have no CPU or memory request, so the scheduler places them blind and they are evicted first under pressure. |
| Medium | CFG-01 | Deployment assess-lab/web | Containers have no CPU or memory request, so the scheduler places them blind and they are evicted first under pressure. |
| Medium | CFG-02 | Deployment assess-lab/debug-tools | Containers have no memory limit, so one leak can exhaust the node's memory. |
| Medium | CFG-02 | Deployment assess-lab/web | Containers have no memory limit, so one leak can exhaust the node's memory. |
| Low | CFG-03 | Deployment assess-lab/web | The workload backs a Service but has no readiness probe, so traffic reaches pods before they can serve it. |
| Low | CFG-04 | Deployment assess-lab/debug-tools | Images use latest or no tag, so a restart can pull a different build. |
| Low | CFG-05 | Namespace assess-lab | Namespace assess-lab has 6 pods and no ResourceQuota, so nothing caps what it can consume. |
| Low | CFG-07 | Namespace assess-lab | Pod Security Admission does not restrict pods in assess-lab, so privileged pods are accepted. |

### CFG-06 ResourceQuota nearly exhausted: ResourceQuota assess-locked/pods

> **The quota is used up: new pods or objects that need pods are rejected in assess-locked.**

Evidence:

- pods: used 1 of 1 (100%)

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Raise the quota or free capacity in the namespace.

```
kubectl describe resourcequota -n assess-locked pods
```

### CFG-01 Resource requests missing: Deployment assess-lab/debug-tools

> **Containers have no CPU or memory request, so the scheduler places them blind and they are evicted first under pressure.**

Evidence:

- spec.containers[debug].resources: resources.requests.cpu, memory not set

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Set resources.requests for cpu and memory from observed usage (or add a LimitRange with defaults to the namespace).

### CFG-01 Resource requests missing: Deployment assess-lab/web

> **Containers have no CPU or memory request, so the scheduler places them blind and they are evicted first under pressure.**

Evidence:

- spec.containers[web].resources: resources.requests.cpu, memory not set

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Set resources.requests for cpu and memory from observed usage (or add a LimitRange with defaults to the namespace).

### CFG-02 Memory limit missing: Deployment assess-lab/debug-tools

> **Containers have no memory limit, so one leak can exhaust the node's memory.**

Evidence:

- spec.containers[debug].resources.limits.memory: not set

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Set resources.limits.memory a little above peak usage.

### CFG-02 Memory limit missing: Deployment assess-lab/web

> **Containers have no memory limit, so one leak can exhaust the node's memory.**

Evidence:

- spec.containers[web].resources.limits.memory: not set

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Set resources.limits.memory a little above peak usage.

### CFG-03 No readiness probe on a Service backend: Deployment assess-lab/web

> **The workload backs a Service but has no readiness probe, so traffic reaches pods before they can serve it.**

Evidence:

- readinessProbe: not set on web

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Add a readinessProbe (an HTTP health endpoint or TCP check).

### CFG-04 Mutable image tag: Deployment assess-lab/debug-tools

> **Images use latest or no tag, so a restart can pull a different build.**

Evidence:

- spec.containers[debug].image: busybox:latest

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Pin a version tag or, better, a digest (image@sha256:…).

### CFG-05 Namespace has no ResourceQuota: Namespace assess-lab

> **Namespace assess-lab has 6 pods and no ResourceQuota, so nothing caps what it can consume.**

Evidence:

- ResourceQuotas in assess-lab: 0

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Add a ResourceQuota for requests.cpu, requests.memory and pods.

### CFG-07 Namespace does not enforce a Pod Security Standard: Namespace assess-lab

> **Pod Security Admission does not restrict pods in assess-lab, so privileged pods are accepted.**

Evidence:

- label pod-security.kubernetes.io/enforce: not set

Suggested fix (Kurix is read-only: these fixes are suggestions and were not applied.): Label the namespace pod-security.kubernetes.io/enforce=baseline (or restricted); try it first with the warn label.

```
kubectl label --dry-run=server --overwrite ns assess-lab pod-security.kubernetes.io/enforce=baseline
```

## Checks

| Check | Area | What it looks for | Result |
| --- | --- | --- | --- |
| NET-01 | Networking | Service selector matches no pods | 1 failed |
| NET-02 | Networking | Service has no ready endpoints | passed |
| NET-03 | Networking | Service target port not exposed by its pods | 1 failed |
| NET-04 | Networking | LoadBalancer has no external address | passed |
| NET-05 | Networking | LoadBalancer open to every source address | 1 failed |
| NET-06 | Networking | Cluster DNS unavailable | passed |
| NET-07 | Networking | Cluster DNS has a single ready replica | passed |
| NET-08 | Networking | Ingress backend Service not found | 1 failed |
| NET-09 | Networking | Ingress backend port not on the Service | 1 failed |
| NET-10 | Networking | Ingress backend has no ready endpoints | passed |
| NET-11 | Networking | Ingress class not found | 1 failed |
| NET-12 | Networking | Ingress TLS Secret not found | 1 failed |
| NET-13 | Networking | Host and path claimed by more than one Ingress | passed |
| NET-14 | Networking | Ingress has no address | 1 failed |
| NET-15 | Networking | Namespace has no NetworkPolicy | 1 failed |
| NET-16 | Networking | NetworkPolicy selects no pods | 1 failed |
| NET-17 | Networking | Service backends blocked by NetworkPolicy | 1 failed |
| SEC-01 | Security and RBAC | Privileged container | 1 failed |
| SEC-02 | Security and RBAC | Pod shares host namespaces | 1 failed |
| SEC-03 | Security and RBAC | hostPath volume | 1 failed |
| SEC-04 | Security and RBAC | Dangerous Linux capabilities added | 1 failed |
| SEC-05 | Security and RBAC | Container runs as root (UID 0) | 1 failed |
| SEC-06 | Security and RBAC | Non-root not enforced | 3 failed |
| SEC-07 | Security and RBAC | Container hardening incomplete | 4 failed |
| SEC-08 | Security and RBAC | Workload runs with cluster-admin rights | 1 failed |
| RBAC-01 | Security and RBAC | cluster-admin granted | 1 failed |
| RBAC-02 | Security and RBAC | Role grants wildcard access | 1 failed |
| RBAC-03 | Security and RBAC | Role can read Secrets cluster-wide | 1 failed |
| RBAC-04 | Security and RBAC | Role can escalate privileges | passed |
| RBAC-05 | Security and RBAC | Access granted to anonymous or all users | 1 failed |
| CFG-01 | Configuration | Resource requests missing | 2 failed |
| CFG-02 | Configuration | Memory limit missing | 2 failed |
| CFG-03 | Configuration | No readiness probe on a Service backend | 1 failed |
| CFG-04 | Configuration | Mutable image tag | 1 failed |
| CFG-05 | Configuration | Namespace has no ResourceQuota | 1 failed |
| CFG-06 | Configuration | ResourceQuota nearly exhausted | 1 failed |
| CFG-07 | Configuration | Namespace does not enforce a Pod Security Standard | 1 failed |

Kurix reads the cluster only (GET/LIST). Each finding comes from a deterministic check against the fields and events cited; no AI model was used. Ingress TLS Secrets are checked for existence only; Secret values are never read.
