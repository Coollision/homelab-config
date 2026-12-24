package smb

import (
	"context"
	"testing"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"homelab/storage-operator/internal/render"
)

func TestUpdatePVCAnnotationsOnlyOnChange(t *testing.T) {
	ctx := context.Background()
	key := types.NamespacedName{Namespace: "ns", Name: "data"}
	c := fake.NewClientBuilder().WithObjects(&corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name},
	}).Build()
	now := time.Unix(1700000000, 0)
	r := &Reconciler{Reader: c, Writer: c, Now: func() time.Time { return now }}

	get := func() corev1.PersistentVolumeClaim {
		var p corev1.PersistentVolumeClaim
		if err := c.Get(ctx, key, &p); err != nil {
			t.Fatal(err)
		}
		return p
	}

	r.updatePVCAnnotations(ctx, logr.Discard(), key.Namespace, key.Name, "detached", "")
	first := get()
	if first.Annotations[render.AnnotPVCStatus] != "detached" {
		t.Fatalf("first write missing: %v", first.Annotations)
	}

	now = now.Add(time.Minute)
	r.updatePVCAnnotations(ctx, logr.Discard(), key.Namespace, key.Name, "detached", "")
	if got := get().ResourceVersion; got != first.ResourceVersion {
		t.Errorf("unchanged status was written again: %s -> %s", first.ResourceVersion, got)
	}

	r.updatePVCAnnotations(ctx, logr.Discard(), key.Namespace, key.Name, "ready", "/data")
	changed := get()
	if changed.Annotations[render.AnnotPVCStatus] != "ready" ||
		changed.Annotations[render.AnnotPVCLastUpdate] == first.Annotations[render.AnnotPVCLastUpdate] {
		t.Errorf("change not written: %v", changed.Annotations)
	}
}
