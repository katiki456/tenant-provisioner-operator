/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	tenancyv1alpha1 "github.com/katiki456/tenant-provisioner-operator/api/v1alpha1"
)

var _ = Describe("Tenant Controller", func() {
	const tenantName = "acme"
	const nsName = "tenant-" + tenantName

	ctx := context.Background()
	tenantKey := types.NamespacedName{Name: tenantName}

	reconcileOnce := func() {
		r := &TenantReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: tenantKey})
		ExpectWithOffset(1, err).NotTo(HaveOccurred())
	}

	BeforeEach(func() {
		tenant := &tenancyv1alpha1.Tenant{
			ObjectMeta: metav1.ObjectMeta{Name: tenantName},
			Spec: tenancyv1alpha1.TenantSpec{
				DisplayName: "ACME Data Science",
				Owner:       "ds-team@acme.example",
				Quota: tenancyv1alpha1.TenantQuota{
					CPU:    "2",
					Memory: "4Gi",
					Pods:   10,
				},
			},
		}
		err := k8sClient.Get(ctx, tenantKey, &tenancyv1alpha1.Tenant{})
		if err != nil && errors.IsNotFound(err) {
			Expect(k8sClient.Create(ctx, tenant)).To(Succeed())
		}
	})

	AfterEach(func() {
		tenant := &tenancyv1alpha1.Tenant{}
		if err := k8sClient.Get(ctx, tenantKey, tenant); err == nil {
			Expect(k8sClient.Delete(ctx, tenant)).To(Succeed())
		}
		// envtest has no namespace controller, so namespaces linger in
		// Terminating; tests must therefore not assume the namespace is gone.
	})

	It("provisions namespace, quota, network policy, service account, and role binding", func() {
		reconcileOnce()

		By("creating the tenant namespace with labels and annotations")
		ns := &corev1.Namespace{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: nsName}, ns)).To(Succeed())
		Expect(ns.Labels).To(HaveKeyWithValue("tenancy.katiki456.dev/tenant", tenantName))
		Expect(ns.Annotations).To(HaveKeyWithValue("tenancy.katiki456.dev/display-name", "ACME Data Science"))
		Expect(ns.Annotations).To(HaveKeyWithValue("tenancy.katiki456.dev/owner", "ds-team@acme.example"))
		Expect(ns.OwnerReferences).To(HaveLen(1))
		Expect(ns.OwnerReferences[0].Kind).To(Equal("Tenant"))

		By("creating the ResourceQuota from spec.quota")
		quota := &corev1.ResourceQuota{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: quotaName, Namespace: nsName}, quota)).To(Succeed())
		Expect(quota.Spec.Hard.Name(corev1.ResourceRequestsCPU, "").String()).To(Equal("2"))
		Expect(quota.Spec.Hard.Name(corev1.ResourceRequestsMemory, "").String()).To(Equal("4Gi"))
		Expect(quota.Spec.Hard.Name(corev1.ResourcePods, "").String()).To(Equal("10"))

		By("creating the same-namespace-only NetworkPolicy")
		netpol := &networkingv1.NetworkPolicy{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: netpolName, Namespace: nsName}, netpol)).To(Succeed())
		Expect(netpol.Spec.PolicyTypes).To(ConsistOf(networkingv1.PolicyTypeIngress))
		Expect(netpol.Spec.Ingress).To(HaveLen(1))

		By("creating the tenant ServiceAccount and admin RoleBinding")
		sa := &corev1.ServiceAccount{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: serviceAccountName, Namespace: nsName}, sa)).To(Succeed())
		rb := &rbacv1.RoleBinding{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: roleBindingName, Namespace: nsName}, rb)).To(Succeed())
		Expect(rb.RoleRef.Name).To(Equal("admin"))
		Expect(rb.Subjects).To(ConsistOf(rbacv1.Subject{
			Kind:      rbacv1.ServiceAccountKind,
			Name:      serviceAccountName,
			Namespace: nsName,
		}))

		By("reporting Ready=True with the namespace in status")
		tenant := &tenancyv1alpha1.Tenant{}
		Expect(k8sClient.Get(ctx, tenantKey, tenant)).To(Succeed())
		Expect(tenant.Status.Namespace).To(Equal(nsName))
		cond := meta.FindStatusCondition(tenant.Status.Conditions, conditionReady)
		Expect(cond).NotTo(BeNil())
		Expect(cond.Status).To(Equal(metav1.ConditionTrue))
	})

	It("reverts out-of-band quota edits on the next reconcile", func() {
		reconcileOnce()

		quota := &corev1.ResourceQuota{}
		quotaKey := types.NamespacedName{Name: quotaName, Namespace: nsName}
		Expect(k8sClient.Get(ctx, quotaKey, quota)).To(Succeed())

		By("simulating someone bumping the CPU quota by hand")
		hard := quota.Spec.Hard
		cpu := hard[corev1.ResourceRequestsCPU]
		cpu.Add(cpu) // double it
		hard[corev1.ResourceRequestsCPU] = cpu
		Expect(k8sClient.Update(ctx, quota)).To(Succeed())

		reconcileOnce()

		Expect(k8sClient.Get(ctx, quotaKey, quota)).To(Succeed())
		Expect(quota.Spec.Hard.Name(corev1.ResourceRequestsCPU, "").String()).To(Equal("2"))
	})

	It("removes the NetworkPolicy when isolation is disabled", func() {
		reconcileOnce()

		netpolKey := types.NamespacedName{Name: netpolName, Namespace: nsName}
		Expect(k8sClient.Get(ctx, netpolKey, &networkingv1.NetworkPolicy{})).To(Succeed())

		By("disabling isolation on the tenant")
		tenant := &tenancyv1alpha1.Tenant{}
		Expect(k8sClient.Get(ctx, tenantKey, tenant)).To(Succeed())
		isolated := false
		tenant.Spec.Isolated = &isolated
		Expect(k8sClient.Update(ctx, tenant)).To(Succeed())

		reconcileOnce()

		err := k8sClient.Get(ctx, netpolKey, &networkingv1.NetworkPolicy{})
		Expect(errors.IsNotFound(err)).To(BeTrue())
	})
})
