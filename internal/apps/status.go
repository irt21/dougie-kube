package apps

import (
	"time"

	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	kustomizev1 "github.com/fluxcd/kustomize-controller/api/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type State string

const (
	NotInstalled State = "not-installed"
	SetupPending State = "setup-pending" // customised install that was interrupted
	Progressing  State = "progressing"
	Healthy      State = "healthy"
	Failed       State = "failed"
	Paused       State = "paused"
	Uninstalling State = "uninstalling"
	DeletingData State = "deleting-data"
)

// Flux reports a source as not ready while it is still being fetched for the
// first time. Only call that a failure once it has lasted a while.
const sourceGrace = 2 * time.Minute

// deriveState folds the Flux objects behind an app into one state. Any of the
// arguments may be nil when the object does not exist.
func deriveState(ks *kustomizev1.Kustomization, hr *helmv2.HelmRelease, ns *corev1.Namespace, now time.Time) (State, string) {
	if ks == nil {
		switch {
		case hr != nil:
			return Uninstalling, ""
		case ns != nil && !ns.DeletionTimestamp.IsZero():
			return DeletingData, ""
		}
		return NotInstalled, ""
	}
	if !ks.DeletionTimestamp.IsZero() {
		return Uninstalling, ""
	}
	if isSetupPending(ks) {
		return SetupPending, ""
	}
	if ks.Spec.Suspend || (hr != nil && hr.Spec.Suspend) {
		return Paused, "Flux is suspended for this app. Changes will not be applied."
	}
	// Compare against the condition's own generation: status.observedGeneration
	// lags behind while Flux is stuck, which is exactly when users need to know.
	if c := meta.FindStatusCondition(ks.Status.Conditions, "Ready"); c != nil &&
		c.ObservedGeneration == ks.Generation && c.Status == metav1.ConditionFalse {
		return Failed, c.Message
	}
	if hr == nil {
		return Progressing, "Waiting for Flux to create the app"
	}
	c := meta.FindStatusCondition(hr.Status.Conditions, "Ready")
	if c == nil || c.ObservedGeneration != hr.Generation {
		return Progressing, "Waiting for Flux"
	}
	switch c.Status {
	case metav1.ConditionTrue:
		return Healthy, c.Message
	case metav1.ConditionFalse:
		waiting := c.Reason == "SourceNotReady" || c.Reason == "DependencyNotReady"
		if waiting && now.Sub(c.LastTransitionTime.Time) < sourceGrace {
			return Progressing, c.Message
		}
		return Failed, c.Message
	}
	return Progressing, c.Message
}

func isSetupPending(ks *kustomizev1.Kustomization) bool {
	return ks.Annotations[setupAnnotation] == "pending"
}
