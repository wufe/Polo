package models

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// KubernetesConfiguration describes the sessions of an application with runtime: kubernetes.
// Each session is a Helm release in a namespace of its own; Polo proxies to one of its services.
type KubernetesConfiguration struct {
	// Context and Kubeconfig choose the cluster (default: in the cluster when Polo runs
	// in a pod, the current context of kubectl otherwise)
	Context    string `yaml:"context" json:"context"`
	Kubeconfig string `yaml:"kubeconfig" json:"kubeconfig"`
	// Namespace of a session; accepts placeholders (default polo-{{dns_name}})
	Namespace string `yaml:"namespace" json:"namespace"`
	// Labels are added to the namespace, next to Polo's own
	Labels map[string]string  `yaml:"labels" json:"labels"`
	Helm   KubernetesHelm     `yaml:"helm" json:"helm"`
	Ready  KubernetesReady    `yaml:"ready" json:"ready"`
	Expose KubernetesExposure `yaml:"expose" json:"expose"`
}

type KubernetesHelm struct {
	// Chart is a folder of the checkout (./deploy/chart), or a chart reference (oci://…, repo/chart)
	Chart   string `yaml:"chart" json:"chart"`
	Version string `yaml:"version" json:"version"`
	// Release name (default: the id of the application)
	Release string `yaml:"release" json:"release"`
	// Values are value files of the checkout
	Values []string `yaml:"values" json:"values"`
	// Set are values on the command line (--set key=value); they accept placeholders
	Set map[string]string `yaml:"set" json:"set"`
	// ValuesInline is a values document with placeholders ({{port2}} allocates a port, like
	// in commands), passed after the value files. Lists go here: --set list[0].key replaces
	// the whole list of the chart.
	ValuesInline string `yaml:"values_inline" json:"valuesInline"`
}

type KubernetesReady struct {
	// Deployments that must be available (default: every deployment of the namespace)
	Deployments []string `yaml:"deployments" json:"deployments"`
}

const (
	// KubernetesExposeCluster: Polo runs in the cluster and reaches the service by its DNS name
	KubernetesExposeCluster = "cluster"
	// KubernetesExposePortForward: Polo runs elsewhere, kubectl port-forward brings the service to {{port}}
	KubernetesExposePortForward = "port-forward"
)

type KubernetesExposure struct {
	Service string `yaml:"service" json:"service"`
	Port    int    `yaml:"port" json:"port"`
	// Mode is cluster or port-forward (default: cluster inside a pod, port-forward otherwise)
	Mode string `yaml:"mode" json:"mode"`
}

// inCluster tells whether Polo runs in a Kubernetes pod
func inCluster() bool {
	return os.Getenv("KUBERNETES_SERVICE_HOST") != ""
}

// validateKubernetes checks the kubernetes section and fills in its defaults (and the target)
func (configuration *ApplicationConfiguration) validateKubernetes() error {
	k := configuration.Kubernetes
	if k == nil {
		return errors.New("application.kubernetes (required with runtime: kubernetes) not defined")
	}
	if k.Helm.Chart == "" {
		return errors.New("application.kubernetes.helm.chart (required) not defined")
	}
	if k.Expose.Service == "" || k.Expose.Port <= 0 {
		return errors.New("application.kubernetes.expose.service and .port (required) not defined: the service Polo proxies to")
	}
	if k.Namespace == "" {
		k.Namespace = "polo-{{dns_name}}"
	}
	if k.Helm.Release == "" {
		k.Helm.Release = configuration.ID
	}
	switch k.Expose.Mode {
	case "":
		k.Expose.Mode = KubernetesExposePortForward
		if inCluster() {
			k.Expose.Mode = KubernetesExposeCluster
		}
	case KubernetesExposeCluster, KubernetesExposePortForward:
	default:
		return fmt.Errorf("application.kubernetes.expose.mode %q: use %s or %s", k.Expose.Mode, KubernetesExposeCluster, KubernetesExposePortForward)
	}
	if configuration.Target == "" {
		if k.Expose.Mode == KubernetesExposeCluster {
			configuration.Target = fmt.Sprintf("http://%s.{{kubernetes_namespace}}.svc.cluster.local:%d", k.Expose.Service, k.Expose.Port)
		} else {
			configuration.Target = "http://127.0.0.1:{{port}}"
		}
	}
	if configuration.Commands.Start == nil {
		configuration.Commands.Start = []Command{}
	}
	if configuration.Commands.Stop == nil {
		configuration.Commands.Stop = []Command{}
	}
	return nil
}

// DNSName turns a session alias (brave_turing) or a branch (feature/login) into a
// DNS label (brave-turing, feature-login): lowercase letters, digits and single dashes
func DNSName(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	label := strings.TrimRight(b.String(), "-")
	if len(label) > 63 {
		label = strings.TrimRight(label[:63], "-")
	}
	return label
}
