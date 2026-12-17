package rca

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/magnuscloud/k-vista/internal/inspect"
	"github.com/magnuscloud/k-vista/internal/metrics"
)

var tlNow = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

func ago(d time.Duration) metav1.Time { return metav1.NewTime(tlNow.Add(-d)) }

// timelineWorld is a Deployment rolled from web:1 to web:2 three hours ago,
// whose new pod has been crashing (OOMKilled) since.
func timelineWorld() []runtime.Object {
	labels := map[string]string{"app": "web"}
	one := int32(1)
	tpl := func(image string) corev1.PodTemplateSpec {
		return corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels},
			Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "web", Image: image,
				Env: []corev1.EnvVar{{Name: "DB_PASSWORD", ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
					LocalObjectReference: corev1.LocalObjectReference{Name: "web-secret"}, Key: "pw"}}}}}}}}
	}
	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "web", CreationTimestamp: ago(48 * time.Hour), Annotations: map[string]string{revisionAnnotation: "2"},
			ManagedFields: []metav1.ManagedFieldsEntry{{Manager: "helm", Operation: metav1.ManagedFieldsOperationUpdate, Time: ptrTime(ago(3*time.Hour + 2*time.Minute))}}},
		Spec: appsv1.DeploymentSpec{Replicas: &one, Selector: &metav1.LabelSelector{MatchLabels: labels}, Template: tpl("web:2")},
		Status: appsv1.DeploymentStatus{Conditions: []appsv1.DeploymentCondition{
			{Type: appsv1.DeploymentAvailable, Status: corev1.ConditionFalse, Reason: "MinimumReplicasUnavailable", LastTransitionTime: ago(2*time.Hour + 50*time.Minute)}}},
	}
	rs1 := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "web-1", CreationTimestamp: ago(48 * time.Hour),
		Annotations: map[string]string{revisionAnnotation: "1"}, OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", Name: "web"}}},
		Spec: appsv1.ReplicaSetSpec{Template: tpl("web:1")}}
	rs2 := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "web-2", CreationTimestamp: ago(3 * time.Hour),
		Annotations: map[string]string{revisionAnnotation: "2"}, OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", Name: "web"}}},
		Spec: appsv1.ReplicaSetSpec{Template: tpl("web:2")}}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "web-2-a", Labels: labels, CreationTimestamp: ago(3 * time.Hour),
			OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "web-2"}}},
		Spec: corev1.PodSpec{NodeName: "n1", Containers: tpl("web:2").Spec.Containers},
		Status: corev1.PodStatus{Phase: corev1.PodRunning, StartTime: ptrTime(ago(3 * time.Hour)),
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionFalse, LastTransitionTime: ago(2*time.Hour + 55*time.Minute)}},
			ContainerStatuses: []corev1.ContainerStatus{{Name: "web", RestartCount: 9,
				State:                corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
				LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "OOMKilled", ExitCode: 137, FinishedAt: ago(5 * time.Minute)}}}}},
	}
	node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "n1", CreationTimestamp: ago(30 * 24 * time.Hour)}, Spec: corev1.NodeSpec{ProviderID: "aws:///eu-west-1a/i-0abc"},
		Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue, LastTransitionTime: ago(30 * 24 * time.Hour)}}}}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "web-secret", CreationTimestamp: ago(100 * time.Hour),
		ManagedFields: []metav1.ManagedFieldsEntry{{Manager: "kubectl-edit", Time: ptrTime(ago(4 * time.Hour))}}},
		Data: map[string][]byte{"pw": []byte("hunter2-very-secret")}}
	ev := &corev1.Event{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "bo"}, InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "web-2-a", Namespace: "ns"},
		Type: corev1.EventTypeWarning, Reason: "BackOff", Message: "Back-off restarting failed container", Count: 40,
		FirstTimestamp: ago(50 * time.Minute), LastTimestamp: ago(time.Minute)}
	other := &corev1.Event{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "x"}, InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "unrelated", Namespace: "ns"},
		Type: corev1.EventTypeWarning, Reason: "Failed", FirstTimestamp: ago(time.Minute), LastTimestamp: ago(time.Minute)}
	return []runtime.Object{dep, rs1, rs2, pod, node, secret, ev, other}
}

func ptrTime(t metav1.Time) *metav1.Time { return &t }

type fakeRanger struct {
	res map[string][]metrics.Result
	err error
}

func (f fakeRanger) Range(_ context.Context, expr string, _, _ time.Duration) ([]metrics.Result, error) {
	if f.err != nil {
		return nil, f.err
	}
	for k, v := range f.res {
		if strings.Contains(expr, k) {
			return v, nil
		}
	}
	return nil, nil
}

type fakeCloud struct {
	entries []Entry
	err     error
	got     CloudQuery
}

func (f *fakeCloud) Name() string  { return "cloudtrail" }
func (f *fakeCloud) Label() string { return "AWS CloudTrail" }
func (f *fakeCloud) Changes(_ context.Context, q CloudQuery) ([]Entry, error) {
	f.got = q
	return f.entries, f.err
}

func buildTL(t *testing.T, o TimelineOptions) *Timeline {
	t.Helper()
	o.Now = func() time.Time { return tlNow }
	in := inspect.New(fake.NewSimpleClientset(timelineWorld()...), "test", "test")
	tl, err := BuildTimeline(context.Background(), in, Target{Namespace: "ns", Name: "web"}, o)
	if err != nil {
		t.Fatal(err)
	}
	return tl
}

func findEntry(tl *Timeline, title string) *Entry {
	for i := range tl.Entries {
		if strings.Contains(tl.Entries[i].Title, title) {
			return &tl.Entries[i]
		}
	}
	return nil
}

func TestTimelineKubernetes(t *testing.T) {
	tl := buildTL(t, TimelineOptions{})
	if tl.Target.Kind != "Deployment" {
		t.Fatalf("kind %q", tl.Target.Kind)
	}
	for i := 1; i < len(tl.Entries); i++ {
		if tl.Entries[i].At.After(tl.Entries[i-1].At) {
			t.Fatalf("entries not newest first at %d", i)
		}
	}
	ro := findEntry(tl, "Rollout: revision 2")
	if ro == nil || !strings.Contains(ro.Detail, "web:1 → web:2") || !ro.Suspect {
		t.Fatalf("rollout entry = %+v", ro)
	}
	if e := findEntry(tl, "Container web ended: OOMKilled (exit code 137)"); e == nil || e.Count != 9 || e.Kind != KindFailure {
		t.Fatalf("termination entry = %+v", e)
	}
	if e := findEntry(tl, "Secret web-secret changed"); e == nil || e.Actor != "kubectl-edit" || !e.Suspect {
		t.Fatalf("secret entry = %+v", e)
	}
	if e := findEntry(tl, "Deployment changed"); e == nil || e.Actor != "helm" {
		t.Fatalf("managed fields entry = %+v", e)
	}
	if e := findEntry(tl, "BackOff"); e == nil || e.Count != 40 || e.End == nil {
		t.Fatalf("event entry = %+v", e)
	}
	if findEntry(tl, "Failed") != nil {
		t.Fatal("event about another pod was included")
	}
	// The 48h-old creation and revision 1 are in a 7-day window; the 30-day-old
	// node join is not.
	if findEntry(tl, "Rollout: revision 1") == nil || findEntry(tl, "joined the cluster") != nil {
		t.Fatal("window not applied")
	}
	if tl.Since == nil || !tl.Since.Equal(tlNow.Add(-2*time.Hour-50*time.Minute)) {
		t.Fatalf("since = %v (%s)", tl.Since, tl.SinceFrom)
	}
	if !strings.Contains(tl.Summary, "about 2 hours ago") || !strings.Contains(tl.Summary, "changes landed shortly before it") {
		t.Fatalf("summary %q", tl.Summary)
	}
	for _, e := range tl.Entries {
		if strings.Contains(e.Detail+e.Title, "hunter2") {
			t.Fatal("secret value leaked into the timeline")
		}
	}
	if st := source(tl, "prometheus"); st.State != StateSkipped {
		t.Fatalf("prometheus source = %+v", st)
	}
	if st := source(tl, "kubernetes"); st.State != StateOK || st.Entries == 0 {
		t.Fatalf("kubernetes source = %+v", st)
	}
}

func source(tl *Timeline, name string) SourceInfo {
	for _, s := range tl.Sources {
		if s.Name == name {
			return s
		}
	}
	return SourceInfo{}
}

func TestTimelineWindow(t *testing.T) {
	tl := buildTL(t, TimelineOptions{Window: 24 * time.Hour})
	if findEntry(tl, "Rollout: revision 1") != nil {
		t.Fatal("48h-old revision shown in a 1-day window")
	}
	if !tl.From.Equal(tlNow.Add(-24 * time.Hour)) {
		t.Fatalf("from = %v", tl.From)
	}
}

func TestTimelinePrometheusAndCloud(t *testing.T) {
	pts := func(vals ...float64) []metrics.Point {
		var out []metrics.Point
		start := tlNow.Add(-time.Duration(len(vals)) * time.Hour)
		for i, v := range vals {
			out = append(out, metrics.Point{float64(start.Add(time.Duration(i) * time.Hour).Unix()), v})
		}
		return out
	}
	r := fakeRanger{res: map[string][]metrics.Result{
		"restarts_total":       {{Points: pts(0, 0, 2, 3, 0, 1, 2, 3, 3, 4)}},
		"replicas_unavailable": {{Points: pts(0, 0, 0, 0, 0, 0, 1, 1, 1, 1)}},
	}}
	cloud := &fakeCloud{entries: []Entry{{At: tlNow.Add(-5*time.Hour - 30*time.Minute), Source: "cloudtrail", Kind: KindChange, Title: "UpdateNodegroupVersion", Actor: "alice"}}}
	tl := buildTL(t, TimelineOptions{Metrics: r, Cloud: []CloudHistory{cloud}})
	if st := source(tl, "prometheus"); st.State != StateOK || st.Entries != 3 {
		t.Fatalf("prometheus = %+v", st)
	}
	// The ongoing restart run started 5 hours ago, before the pods' own record.
	if tl.Since == nil || !tl.Since.Equal(tlNow.Add(-5*time.Hour)) || !strings.HasPrefix(tl.SinceFrom, "Prometheus") {
		t.Fatalf("since = %v %q", tl.Since, tl.SinceFrom)
	}
	e := findEntry(tl, "UpdateNodegroupVersion")
	if e == nil || !e.Suspect {
		t.Fatalf("cloud entry = %+v", e)
	}
	if len(cloud.got.Nodes) != 1 || cloud.got.Nodes[0].ProviderID != "aws:///eu-west-1a/i-0abc" {
		t.Fatalf("cloud query nodes = %+v", cloud.got.Nodes)
	}
	if st := source(tl, "cloudtrail"); st.State != StateOK || st.Entries != 1 {
		t.Fatalf("cloud source = %+v", st)
	}
}

func TestTimelineSourcesDegrade(t *testing.T) {
	cloud := &fakeCloud{err: &SourceError{State: StateDenied, Note: "no permission"}}
	tl := buildTL(t, TimelineOptions{Metrics: fakeRanger{err: metrics.ErrNoPrometheus}, Cloud: []CloudHistory{cloud},
		Skipped: []SourceInfo{{Name: "activitylog", Label: "Azure Activity Log", State: StateSkipped, Note: "not Azure"}}})
	if st := source(tl, "prometheus"); st.State != StateUnavailable || st.Note == "" {
		t.Fatalf("prometheus = %+v", st)
	}
	if st := source(tl, "cloudtrail"); st.State != StateDenied {
		t.Fatalf("cloud = %+v", st)
	}
	if st := source(tl, "activitylog"); st.State != StateSkipped {
		t.Fatalf("skipped = %+v", st)
	}
	if len(tl.Entries) == 0 {
		t.Fatal("Kubernetes entries lost when other sources failed")
	}
	cloud.err = errors.New("boom")
	tl = buildTL(t, TimelineOptions{Cloud: []CloudHistory{cloud}})
	if st := source(tl, "cloudtrail"); st.State != StateUnavailable || st.Note != "boom" {
		t.Fatalf("cloud = %+v", st)
	}
}

func TestTimelineNotFound(t *testing.T) {
	in := inspect.New(fake.NewSimpleClientset(), "test", "test")
	_, err := BuildTimeline(context.Background(), in, Target{Namespace: "ns", Name: "nope"}, TimelineOptions{})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestRuns(t *testing.T) {
	p := func(sec, v float64) metrics.Point { return metrics.Point{sec, v} }
	got := runs([]metrics.Result{{Points: []metrics.Point{p(0, 1), p(60, 2), p(120, 0), p(180, 5), p(360, 1)}}}, 0.5)
	if len(got) != 3 || got[0].sum != 3 || got[1].max != 5 {
		t.Fatalf("runs = %+v", got)
	}
}
