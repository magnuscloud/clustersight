package inspect

import (
	"context"
	"strings"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/magnuscloud/k-vista/internal/triage"
)

func pendingClaim(ns, name, sc string) *corev1.PersistentVolumeClaim {
	return &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, CreationTimestamp: metav1.NewTime(t0.Add(-time.Hour))},
		Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &sc}, Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending}}
}

func group(h *ClusterHealth, key string) *FindingGroup {
	for i := range h.Groups {
		if h.Groups[i].Key == key {
			return &h.Groups[i]
		}
	}
	return nil
}

func TestHealthGroupsByRootCause(t *testing.T) {
	waits := func(ns, name, claim string) *corev1.Pod {
		p := pod(ns, name, corev1.PodPending)
		p.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: "Unschedulable", Message: "pod has unbound immediate PersistentVolumeClaims"}}
		p.Spec.Volumes = []corev1.Volume{{Name: "d", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: claim}}}}
		return p
	}
	pull := func(ns, name string) *corev1.Pod {
		return pod(ns, name, corev1.PodPending, corev1.ContainerStatus{Name: "web", Image: "registry.local/web:9",
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}}})
	}
	objs := []runtime.Object{
		readyNode("n", true),
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "payments", Labels: map[string]string{"env": "production"}}},
		&storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: "gp2", Annotations: map[string]string{"storageclass.kubernetes.io/is-default-class": "true"}}},
		pendingClaim("payments", "data-0", "gp3"), pendingClaim("payments", "data-1", "gp3"), pendingClaim("orders-dev", "cache", "gp3"),
		waits("payments", "db-0", "data-0"), waits("payments", "db-1", "data-1"),
		pull("orders-dev", "web-a"), pull("orders-dev", "web-b"),
		pod("kube-system", "aws-node-x", corev1.PodRunning, waiting("aws-node", "CrashLoopBackOff", 9)),
	}
	in := newTestInspector(objs...)
	in.now = func() time.Time { return t0 }
	h, err := in.Health(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sc := group(h, "health|storageclass|gp3")
	if sc == nil || sc.Count != 5 || !sc.Shared || sc.Title != "StorageClass gp3 does not exist" || sc.Env != triage.Prod ||
		len(sc.Namespaces) != 2 {
		t.Fatalf("StorageClass group = %+v; groups %+v", sc, h.Groups)
	}
	img := group(h, "health|image|registry.local/web:9")
	if img == nil || img.Count != 2 || img.Env != triage.NonProd {
		t.Errorf("image group = %+v", img)
	}
	if h.Groups[0].Key != sc.Key {
		t.Errorf("the production StorageClass problem should rank first, got %+v", h.Groups[0])
	}
	if sys := group(h, "health|one|Pod|kube-system/aws-node-x"); sys == nil || !sys.System {
		t.Errorf("system group = %+v", sys)
	}
	if len(h.Groups) != 3 {
		t.Errorf("%d groups for %d findings: %+v", len(h.Groups), len(h.Findings), h.Groups)
	}
	for i, f := range h.Findings {
		if i > 0 && h.Findings[i-1].Impact < f.Impact {
			t.Fatal("findings are not sorted by impact")
		}
		if g := group(h, f.Group); g == nil || !containsInt(g.Members, i) {
			t.Errorf("finding %s/%s is not in its group %s", f.Kind, f.Name, f.Group)
		}
	}
}

func containsInt(l []int, n int) bool {
	for _, x := range l {
		if x == n {
			return true
		}
	}
	return false
}

func TestOldFailuresDecayAndCronJobsShowTheirState(t *testing.T) {
	old := job("ops", "mira-backuprestore-export-20250911", true, "", t0.Add(-90*24*time.Hour))
	old.Status.Conditions[0].LastTransitionTime = metav1.NewTime(t0.Add(-90 * 24 * time.Hour))
	yesterday := job("ops", "reindex", true, "", t0.Add(-30*time.Hour))
	recovered := job("ops", "sync-1", true, "sync", t0.Add(-3*time.Hour))
	failing := job("ops", "report-1", true, "report", t0.Add(-2*time.Hour))
	cronSync := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Namespace: "ops", Name: "sync"},
		Status: batchv1.CronJobStatus{LastSuccessfulTime: ptr(metav1.NewTime(t0.Add(-time.Hour)))}}
	cronReport := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Namespace: "ops", Name: "report"}, Spec: batchv1.CronJobSpec{Schedule: "0 * * * *"},
		Status: batchv1.CronJobStatus{LastScheduleTime: ptr(metav1.NewTime(t0.Add(-2 * time.Hour))), LastSuccessfulTime: ptr(metav1.NewTime(t0.Add(-5 * 24 * time.Hour)))}}
	in := newTestInspector(readyNode("n", true), old, yesterday, recovered, failing, cronSync, cronReport)
	in.now = func() time.Time { return t0 }
	h, err := in.Health(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if f := find(h, "Job", "ops/mira-backuprestore-export-20250911"); f == nil || !f.Stale || f.Severity != StatusWarning || !strings.Contains(f.Message, "3 months ago") {
		t.Errorf("a months-old failed Job should be stale: %+v", f)
	}
	if f := find(h, "Job", "ops/reindex"); f == nil || f.Stale || f.Severity != StatusWarning {
		t.Errorf("a day-old failure is a warning: %+v", f)
	}
	if find(h, "CronJob", "ops/sync") != nil {
		t.Error("a CronJob whose later run succeeded is not a finding")
	}
	f := find(h, "CronJob", "ops/report")
	if f == nil || f.Severity != StatusCritical || !strings.Contains(f.Message, "Now: runs on schedule 0 * * * *, last scheduled 2h ago, last success 5 days ago") {
		t.Errorf("CronJob finding = %+v", f)
	}
	if h.Status != StatusCritical {
		t.Errorf("status = %s", h.Status)
	}

	// Without the failing CronJob, only stale history and a warning remain.
	in = newTestInspector(readyNode("n", true), old, pod("kube-system", "coredns-x", corev1.PodRunning, waiting("coredns", "CrashLoopBackOff", 3)))
	in.now = func() time.Time { return t0 }
	if h, _ = in.Health(context.Background()); h.Status != StatusWarning {
		t.Errorf("stale history and a system namespace problem give Warning, got %s", h.Status)
	}
}
