package apps

import (
	"testing"
	"time"

	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	kustomizev1 "github.com/fluxcd/kustomize-controller/api/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestDeriveState(t *testing.T) {
	now := time.Now()
	gone := metav1.NewTime(now)
	ready := func(status metav1.ConditionStatus, reason string, age time.Duration) []metav1.Condition {
		return []metav1.Condition{{Type: "Ready", Status: status, Reason: reason, LastTransitionTime: metav1.NewTime(now.Add(-age))}}
	}
	ks := func(f func(*kustomizev1.Kustomization)) *kustomizev1.Kustomization {
		k := &kustomizev1.Kustomization{}
		k.Status.Conditions = ready(metav1.ConditionTrue, "", 0)
		if f != nil {
			f(k)
		}
		return k
	}
	hr := func(c []metav1.Condition) *helmv2.HelmRelease {
		h := &helmv2.HelmRelease{}
		h.Status.Conditions = c
		return h
	}
	healthy := hr(ready(metav1.ConditionTrue, "", 0))
	suspended := healthy.DeepCopy()
	suspended.Spec.Suspend = true
	stuck := hr(ready(metav1.ConditionFalse, "SourceNotReady", time.Hour))
	stuck.Status.ObservedGeneration = -1
	outdated := healthy.DeepCopy()
	outdated.Generation = 2

	for name, tc := range map[string]struct {
		ks   *kustomizev1.Kustomization
		hr   *helmv2.HelmRelease
		ns   *corev1.Namespace
		want State
	}{
		"nothing":               {want: NotInstalled},
		"namespace retained":    {ns: &corev1.Namespace{}, want: NotInstalled},
		"namespace terminating": {ns: &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{DeletionTimestamp: &gone}}, want: DeletingData},
		"release still going":   {hr: healthy, want: Uninstalling},
		"kustomization going":   {ks: ks(func(k *kustomizev1.Kustomization) { k.DeletionTimestamp = &gone }), hr: healthy, want: Uninstalling},
		"interrupted setup": {ks: ks(func(k *kustomizev1.Kustomization) {
			k.Annotations = map[string]string{setupAnnotation: "pending"}
		}), hr: suspended, want: SetupPending},
		"suspended release":       {ks: ks(nil), hr: suspended, want: Paused},
		"suspended kustomization": {ks: ks(func(k *kustomizev1.Kustomization) { k.Spec.Suspend = true }), hr: healthy, want: Paused},
		"apply failed": {ks: ks(func(k *kustomizev1.Kustomization) {
			k.Status.Conditions = ready(metav1.ConditionFalse, "BuildFailed", 0)
		}), want: Failed},
		"no release yet":      {ks: ks(nil), want: Progressing},
		"healthy":             {ks: ks(nil), hr: healthy, want: Healthy},
		"new spec unseen":     {ks: ks(nil), hr: outdated, want: Progressing},
		"upgrading":           {ks: ks(nil), hr: hr(ready(metav1.ConditionUnknown, "Progressing", 0)), want: Progressing},
		"upgrade failed":      {ks: ks(nil), hr: hr(ready(metav1.ConditionFalse, "UpgradeFailed", 0)), want: Failed},
		"chart fetching":      {ks: ks(nil), hr: hr(ready(metav1.ConditionFalse, "SourceNotReady", time.Second)), want: Progressing},
		"chart never arrives": {ks: ks(nil), hr: stuck, want: Failed},
	} {
		if got, _ := deriveState(tc.ks, tc.hr, tc.ns, now); got != tc.want {
			t.Errorf("%s: got %s, want %s", name, got, tc.want)
		}
	}
}
