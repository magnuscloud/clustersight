# K-Vista sign-in

K-Vista can reach clusters in three ways. Each one now has a built-in path
where it matters, and the kubeconfig folder stays as a fallback.

## What exists

| Source | How K-Vista signs in | Where |
|---|---|---|
| AWS SSO (IAM Identity Center) | Own device-code sign-in; token in the AWS CLI's SSO cache file (mode 0600), shared with the AWS CLI | `internal/onboard/sso.go`, `/setup` page |
| AWS STS (pasted keys) | Keys kept in K-Vista's own credentials file (0600) | `internal/onboard`, `/setup` |
| EKS clusters | Own EKS token from the SSO or STS sign-in, cached in the K-Vista home | `internal/onboard/token.go` |
| Private EKS | SSM tunnel that K-Vista opens itself through a bastion (optional, per cluster) | `internal/onboard/tunnel.go` |
| Kubeconfig folder | Reads each file; the file's own exec plugin (`aws`, `az`, `gcloud`) signs in | `internal/kube/folder.go`, Kubeconfig folder page |
| Wayfinder | Opens tunnels for folder clusters that need them, through Wayfinder's own command | `internal/wayfinder` |

## What changes (this step)

- **Azure sign-in is built in.** `internal/azsignin` uses the OAuth device code
  flow against Microsoft Entra ID, with the Azure CLI's public client ID. No
  `az` or `kubelogin` is needed. K-Vista lists the subscriptions and AKS
  clusters through Azure Resource Manager (read only), and connects to each
  cluster that has Entra sign-in on, with an Entra token for the AKS server
  application added to each request.
- **Tokens stay in memory.** Nothing is written to disk and no token reaches
  the UI or logs. Closing K-Vista ends the Azure sign-in.
- **Connections.** Azure clusters are named `azure:<subscription>/<resource group>/<cluster>`.
  The connection manager opens them with `kube.NewFromRest`, with no
  kubeconfig and no Wayfinder involved. Signing out closes their connections.
- **Routes.** `GET /api/v1/setup/azure/status`, `POST .../azure/login`
  (`{"tenant": ""}`), `POST .../azure/login/cancel`, `POST .../azure/refresh`,
  `POST .../azure/logout`.
- **UI.** An Azure sign-in card on the Kubeconfig folder page.

## Still to do

- Azure clusters need the signed-in user to have Kubernetes RBAC on them.
  Clusters with only local (certificate) accounts are not connected here.
- Private AKS clusters answer only from their own network. They are listed,
  and the connection fails with the network error until K-Vista can reach them.
- Tokens are not kept in the OS keychain. Sign-in is needed again after a restart.
- Clusters with an AWS SSO sign-in and an Azure sign-in both appear in the
  cluster picker. Folder clusters are still listed only while the folder is in use.
- Real sign-in to the person's Azure tenant and any test cluster needs
  explicit approval and cost confirmation, through Remote Control.

## Rules

- Read only. Every cluster or cloud write still needs explicit approval.
- Sign-in never runs a command and never writes a kubeconfig.
