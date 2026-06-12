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
	"fmt"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	tenancyv1alpha1 "github.com/katiki456/tenant-provisioner-operator/api/v1alpha1"
)

const (
	// tenantLabel marks every object provisioned for a tenant.
	tenantLabel = "tenancy.katiki456.dev/tenant"
	// managedByLabel identifies objects owned by this operator.
	managedByLabel = "app.kubernetes.io/managed-by"
	operatorName   = "tenant-provisioner-operator"

	quotaName          = "tenant-quota"
	netpolName         = "tenant-isolation"
	serviceAccountName = "tenant-admin"
	roleBindingName    = "tenant-admin-binding"

	conditionReady = "Ready"
)

// TenantReconciler reconciles a Tenant object
type TenantReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=tenancy.katiki456.dev,resources=tenants,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=tenancy.katiki456.dev,resources=tenants/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=tenancy.katiki456.dev,resources=tenants/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=namespaces;resourcequotas;serviceaccounts,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=networking.k8s.io,resources=networkpolicies,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=rolebindings,verbs=get;list;watch;create;update;patch;delete;bind;escalate

// Reconcile drives a Tenant to its desired state: a dedicated namespace
// containing a ResourceQuota, an isolation NetworkPolicy, a tenant
// ServiceAccount, and a RoleBinding granting that ServiceAccount admin
// rights inside the namespace. All children carry an owner reference to
// the Tenant, so deletion cascades through the garbage collector.
func (r *TenantReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	tenant := &tenancyv1alpha1.Tenant{}
	if err := r.Get(ctx, req.NamespacedName, tenant); err != nil {
		if apierrors.IsNotFound(err) {
			// Tenant deleted; children are garbage-collected via owner refs.
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}
	if !tenant.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	nsName := namespaceNameFor(tenant)

	if err := r.reconcileNamespace(ctx, tenant, nsName); err != nil {
		return r.failed(ctx, tenant, nsName, "NamespaceFailed", err)
	}
	if err := r.reconcileQuota(ctx, tenant, nsName); err != nil {
		return r.failed(ctx, tenant, nsName, "QuotaFailed", err)
	}
	if err := r.reconcileNetworkPolicy(ctx, tenant, nsName); err != nil {
		return r.failed(ctx, tenant, nsName, "NetworkPolicyFailed", err)
	}
	if err := r.reconcileServiceAccount(ctx, tenant, nsName); err != nil {
		return r.failed(ctx, tenant, nsName, "ServiceAccountFailed", err)
	}
	if err := r.reconcileRoleBinding(ctx, tenant, nsName); err != nil {
		return r.failed(ctx, tenant, nsName, "RoleBindingFailed", err)
	}

	tenant.Status.Namespace = nsName
	tenant.Status.ObservedGeneration = tenant.Generation
	meta.SetStatusCondition(&tenant.Status.Conditions, metav1.Condition{
		Type:               conditionReady,
		Status:             metav1.ConditionTrue,
		Reason:             "Provisioned",
		Message:            fmt.Sprintf("namespace %q and tenant resources are in sync", nsName),
		ObservedGeneration: tenant.Generation,
	})
	if err := r.Status().Update(ctx, tenant); err != nil {
		return ctrl.Result{}, err
	}

	log.Info("tenant reconciled", "namespace", nsName)
	return ctrl.Result{}, nil
}

// failed records a Ready=False condition with the given reason before
// returning the reconcile error.
func (r *TenantReconciler) failed(ctx context.Context, tenant *tenancyv1alpha1.Tenant, nsName, reason string, err error) (ctrl.Result, error) {
	meta.SetStatusCondition(&tenant.Status.Conditions, metav1.Condition{
		Type:               conditionReady,
		Status:             metav1.ConditionFalse,
		Reason:             reason,
		Message:            err.Error(),
		ObservedGeneration: tenant.Generation,
	})
	tenant.Status.Namespace = nsName
	if statusErr := r.Status().Update(ctx, tenant); statusErr != nil {
		logf.FromContext(ctx).Error(statusErr, "failed to update tenant status")
	}
	return ctrl.Result{}, err
}

func namespaceNameFor(tenant *tenancyv1alpha1.Tenant) string {
	return "tenant-" + tenant.Name
}

func (r *TenantReconciler) commonLabels(tenant *tenancyv1alpha1.Tenant) map[string]string {
	return map[string]string{
		tenantLabel:    tenant.Name,
		managedByLabel: operatorName,
	}
}

func (r *TenantReconciler) reconcileNamespace(ctx context.Context, tenant *tenancyv1alpha1.Tenant, nsName string) error {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: nsName}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, ns, func() error {
		if ns.Labels == nil {
			ns.Labels = map[string]string{}
		}
		for k, v := range r.commonLabels(tenant) {
			ns.Labels[k] = v
		}
		if ns.Annotations == nil {
			ns.Annotations = map[string]string{}
		}
		ns.Annotations["tenancy.katiki456.dev/display-name"] = tenant.Spec.DisplayName
		if tenant.Spec.Owner != "" {
			ns.Annotations["tenancy.katiki456.dev/owner"] = tenant.Spec.Owner
		}
		return controllerutil.SetControllerReference(tenant, ns, r.Scheme)
	})
	return err
}

func (r *TenantReconciler) reconcileQuota(ctx context.Context, tenant *tenancyv1alpha1.Tenant, nsName string) error {
	quota := &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: quotaName, Namespace: nsName}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, quota, func() error {
		quota.Labels = r.commonLabels(tenant)
		hard := corev1.ResourceList{}
		if cpu := tenant.Spec.Quota.CPU; cpu != "" {
			q, err := resource.ParseQuantity(cpu)
			if err != nil {
				return fmt.Errorf("invalid spec.quota.cpu %q: %w", cpu, err)
			}
			hard[corev1.ResourceRequestsCPU] = q
		}
		if mem := tenant.Spec.Quota.Memory; mem != "" {
			q, err := resource.ParseQuantity(mem)
			if err != nil {
				return fmt.Errorf("invalid spec.quota.memory %q: %w", mem, err)
			}
			hard[corev1.ResourceRequestsMemory] = q
		}
		if pods := tenant.Spec.Quota.Pods; pods > 0 {
			hard[corev1.ResourcePods] = *resource.NewQuantity(int64(pods), resource.DecimalSI)
		}
		quota.Spec.Hard = hard
		return controllerutil.SetControllerReference(tenant, quota, r.Scheme)
	})
	return err
}

// reconcileNetworkPolicy maintains a default-deny-ingress policy that only
// admits traffic from pods in the tenant's own namespace. When the tenant
// opts out of isolation the policy is deleted.
func (r *TenantReconciler) reconcileNetworkPolicy(ctx context.Context, tenant *tenancyv1alpha1.Tenant, nsName string) error {
	netpol := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: netpolName, Namespace: nsName}}

	if tenant.Spec.Isolated != nil && !*tenant.Spec.Isolated {
		err := r.Delete(ctx, netpol)
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, netpol, func() error {
		netpol.Labels = r.commonLabels(tenant)
		netpol.Spec = networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{}, // all pods in the namespace
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{
				{
					From: []networkingv1.NetworkPolicyPeer{
						{PodSelector: &metav1.LabelSelector{}}, // same-namespace only
					},
				},
			},
		}
		return controllerutil.SetControllerReference(tenant, netpol, r.Scheme)
	})
	return err
}

func (r *TenantReconciler) reconcileServiceAccount(ctx context.Context, tenant *tenancyv1alpha1.Tenant, nsName string) error {
	sa := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: serviceAccountName, Namespace: nsName}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, sa, func() error {
		sa.Labels = r.commonLabels(tenant)
		return controllerutil.SetControllerReference(tenant, sa, r.Scheme)
	})
	return err
}

// reconcileRoleBinding grants the tenant ServiceAccount the built-in
// "admin" ClusterRole inside the tenant namespace only.
func (r *TenantReconciler) reconcileRoleBinding(ctx context.Context, tenant *tenancyv1alpha1.Tenant, nsName string) error {
	rb := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: roleBindingName, Namespace: nsName}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, rb, func() error {
		rb.Labels = r.commonLabels(tenant)
		rb.Subjects = []rbacv1.Subject{
			{
				Kind:      rbacv1.ServiceAccountKind,
				Name:      serviceAccountName,
				Namespace: nsName,
			},
		}
		// RoleRef is immutable after creation; only set it on create.
		if rb.RoleRef.Name == "" {
			rb.RoleRef = rbacv1.RoleRef{
				APIGroup: rbacv1.GroupName,
				Kind:     "ClusterRole",
				Name:     "admin",
			}
		}
		return controllerutil.SetControllerReference(tenant, rb, r.Scheme)
	})
	return err
}

// SetupWithManager sets up the controller with the Manager. The operator
// also watches the children it creates so out-of-band changes (e.g. someone
// editing the quota) are reverted on the next reconcile.
func (r *TenantReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&tenancyv1alpha1.Tenant{}).
		Owns(&corev1.Namespace{}).
		Owns(&corev1.ResourceQuota{}).
		Owns(&networkingv1.NetworkPolicy{}).
		Owns(&corev1.ServiceAccount{}).
		Owns(&rbacv1.RoleBinding{}).
		Named("tenant").
		Complete(r)
}
