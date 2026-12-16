package connect

import (
	"strings"

	"github.com/magnuscloud/k-vista/internal/azsignin"
	"github.com/magnuscloud/k-vista/internal/kube"
)

// azState is K-Vista's own Azure sign-in: the in-memory session, the client
// that talks to Azure, and the AKS clusters the sign-in found.
type azState struct {
	sess     *azsignin.Session
	api      *azsignin.Client
	clusters []azsignin.Cluster
}

// azureFor returns the AKS cluster a context name refers to, when it is one
// of the clusters K-Vista signed in to.
func (m *Manager) azureFor(name string) (azureConn, bool) {
	if !strings.HasPrefix(name, azsignin.ContextPrefix) {
		return azureConn{}, false
	}
	m.azMu.RLock()
	defer m.azMu.RUnlock()
	if m.az == nil {
		return azureConn{}, false
	}
	for _, cl := range m.az.clusters {
		if cl.Context() == name {
			return azureConn{st: m.az, cluster: cl}, true
		}
	}
	return azureConn{}, false
}

// azureConn is one AKS cluster to connect to with the Azure sign-in.
type azureConn struct {
	st      *azState
	cluster azsignin.Cluster
}

func (a azureConn) client(name string) (*kube.Client, error) {
	cfg, err := a.st.api.RestConfig(a.st.sess, a.cluster)
	if err != nil {
		return nil, err
	}
	return kube.NewFromRest(cfg, name)
}

// SetAzure replaces K-Vista's Azure sign-in and the clusters it found. A nil
// session signs out: connections to Azure clusters are closed.
func (m *Manager) SetAzure(api *azsignin.Client, sess *azsignin.Session, clusters []azsignin.Cluster) {
	m.azMu.Lock()
	if sess == nil {
		m.az = nil
	} else {
		m.az = &azState{sess: sess, api: api, clusters: append([]azsignin.Cluster(nil), clusters...)}
	}
	m.azMu.Unlock()
	if sess == nil {
		m.dropAzure()
	}
}

// AzureClusters lists the AKS clusters from the current Azure sign-in.
func (m *Manager) AzureClusters() []azsignin.Cluster {
	m.azMu.RLock()
	defer m.azMu.RUnlock()
	if m.az == nil {
		return nil
	}
	return append([]azsignin.Cluster(nil), m.az.clusters...)
}

// azureContexts lists the signed-in AKS clusters for the cluster picker.
func (m *Manager) azureContexts() []ContextInfo {
	m.mu.RLock()
	active := ""
	if m.active != nil {
		active = m.active.name
	}
	m.mu.RUnlock()
	var out []ContextInfo
	for _, cl := range m.AzureClusters() {
		if !cl.EntraAuth || cl.Server == "" {
			continue
		}
		name := cl.Context()
		out = append(out, ContextInfo{
			Context:       kube.Context{Name: name, Cluster: cl.Name, Server: cl.Server},
			Source:        "azure",
			Region:        cl.Location,
			Active:        name == active,
			Authenticated: true,
		})
	}
	return out
}

// dropAzure closes the connections to Azure clusters.
func (m *Manager) dropAzure() {
	m.mu.RLock()
	var gone []*conn
	for n, c := range m.conns {
		if strings.HasPrefix(n, azsignin.ContextPrefix) {
			gone = append(gone, c)
		}
	}
	m.mu.RUnlock()
	for _, c := range gone {
		m.drop(c)
	}
}
