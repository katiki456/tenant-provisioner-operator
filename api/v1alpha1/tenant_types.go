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

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// TenantQuota defines the resource ceilings applied to the tenant's
// namespace through a ResourceQuota object.
type TenantQuota struct {
	// cpu is the total CPU request ceiling across all pods in the
	// tenant namespace (e.g. "4", "2500m").
	// +kubebuilder:default="4"
	// +optional
	CPU string `json:"cpu,omitempty"`

	// memory is the total memory request ceiling across all pods in the
	// tenant namespace (e.g. "8Gi").
	// +kubebuilder:default="8Gi"
	// +optional
	Memory string `json:"memory,omitempty"`

	// pods caps the number of pods that may run in the tenant namespace.
	// +kubebuilder:default=20
	// +kubebuilder:validation:Minimum=1
	// +optional
	Pods int32 `json:"pods,omitempty"`
}

// TenantSpec defines the desired state of Tenant
type TenantSpec struct {
	// displayName is a human-readable name for the tenant, surfaced as a
	// label on every object the operator provisions.
	// +kubebuilder:validation:MinLength=1
	// +required
	DisplayName string `json:"displayName"`

	// owner is the contact (usually an email) responsible for this tenant.
	// +optional
	Owner string `json:"owner,omitempty"`

	// quota holds the resource ceilings for the tenant namespace.
	// +optional
	Quota TenantQuota `json:"quota,omitempty"`

	// isolated controls whether a default-deny NetworkPolicy is created so
	// the tenant namespace only accepts traffic from itself. Disable for
	// tenants that must receive cross-namespace traffic.
	// +kubebuilder:default=true
	// +optional
	Isolated *bool `json:"isolated,omitempty"`
}

// TenantStatus defines the observed state of Tenant.
type TenantStatus struct {
	// namespace is the name of the namespace provisioned for this tenant.
	// +optional
	Namespace string `json:"namespace,omitempty"`

	// observedGeneration is the spec generation most recently reconciled.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// conditions represent the current state of the Tenant resource. The
	// "Ready" condition is True once all child objects exist and match
	// the spec.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=tn
// +kubebuilder:printcolumn:name="Namespace",type=string,JSONPath=`.status.namespace`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// Tenant is a cluster-scoped request for an isolated, quota-bounded
// namespace. The operator provisions the namespace plus its ResourceQuota,
// NetworkPolicy, ServiceAccount, and admin RoleBinding, and lets the
// garbage collector remove them all when the Tenant is deleted.
type Tenant struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of Tenant
	// +required
	Spec TenantSpec `json:"spec"`

	// status defines the observed state of Tenant
	// +optional
	Status TenantStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// TenantList contains a list of Tenant
type TenantList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Tenant `json:"items"`
}

func init() {
	SchemeBuilder.Register(&Tenant{}, &TenantList{})
}
