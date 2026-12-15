import { Link } from "react-router-dom";

/** Shown when the engine started without a reachable cluster configuration. */
export function NoCluster({ reason, canSetup }: { reason?: string; canSetup?: boolean }) {
  return (
    <section className="page">
      <div className="card onboarding">
        <h1>No cluster connected</h1>
        <p>
          K-Vista is running, but it is not connected to a Kubernetes cluster yet. It reads clusters from your kubeconfig,
          the same file <code>kubectl</code> uses, and from the contexts it sets up itself.
        </p>
        {reason && <p className="muted small">Details: {reason}</p>}

        {canSetup && (
          <>
            <h2>Connect your Amazon EKS clusters</h2>
            <p>
              Sign in with AWS SSO and K-Vista finds the AWS accounts and regions that have EKS clusters, discovers the
              clusters and their bastion hosts, and configures access for you, including SSM tunnels to private
              clusters. Read-only, and no keys are stored.
            </p>
            <p>
              <Link to="/setup" className="btn btn-primary">
                Connect AWS
              </Link>
            </p>

            <h2>Or use a folder of kubeconfig files</h2>
            <p>
              Point K-Vista at a folder of kubeconfig files, such as the one Wayfinder writes, and every cluster in it
              is listed. No sign-in button: each file brings its own sign-in.
            </p>
            <p>
              <Link to="/kubeconfigs" className="btn">
                Choose a kubeconfig folder
              </Link>
            </p>
          </>
        )}

        <h2>Try it with the sample cluster</h2>
        <p>Stop K-Vista (Ctrl+C) and start it with built-in sample data:</p>
        <pre>node kvista.cjs ui --demo</pre>

        <h2>Use a kubeconfig you already have</h2>
        <p>Set up access the way you normally would for kubectl, then start K-Vista again. For example:</p>
        <pre>
          {`aws eks update-kubeconfig --name <cluster> --region <region>      # Amazon EKS
az aks get-credentials --resource-group <group> --name <cluster>   # Azure AKS
gcloud container clusters get-credentials <cluster> --region <region>  # Google GKE`}
        </pre>
        <p>Or point K-Vista at a specific kubeconfig file or context:</p>
        <pre>{`node kvista.cjs ui --kubeconfig C:\\path\\to\\config
node kvista.cjs ui --kubeconfig-dir C:\\path\\to\\kubeconfigs
node kvista.cjs ui --context <context-name>`}</pre>
        <p className="muted small">K-Vista is read-only and never changes your cluster.</p>
      </div>
    </section>
  );
}
