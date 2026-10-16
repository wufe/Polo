package models

import (
	"strings"
	"sync"
	"testing"

	"github.com/wufe/polo/pkg/utils"
)

func kubernetesApplication(k *KubernetesConfiguration) *ApplicationConfiguration {
	return &ApplicationConfiguration{
		Name:       "Shop",
		Runtime:    "kubernetes",
		Kubernetes: k,
		SharedConfiguration: SharedConfiguration{
			Remote: "https://example.com/shop.git",
		},
	}
}

func newConfiguration(c *ApplicationConfiguration) (*ApplicationConfiguration, error) {
	return NewApplicationConfiguration(c, func() utils.RWLocker { return &sync.RWMutex{} })
}

func TestKubernetesConfigurationDefaults(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	conf, err := newConfiguration(kubernetesApplication(&KubernetesConfiguration{
		Helm:   KubernetesHelm{Chart: "./chart"},
		Expose: KubernetesExposure{Service: "web", Port: 80},
	}))
	if err != nil {
		t.Fatal(err)
	}
	k := conf.Kubernetes
	if k.Namespace != "polo-{{dns_name}}" || k.Helm.Release != conf.ID || k.Expose.Mode != KubernetesExposePortForward {
		t.Fatalf("defaults = %+v", k)
	}
	// Outside a cluster, the service comes to the port of the session
	if conf.Target != "http://127.0.0.1:{{port}}" {
		t.Fatalf("target = %s", conf.Target)
	}
	// No start or stop commands needed: helm does the work
	if conf.Commands.Start == nil || conf.Commands.Stop == nil {
		t.Fatalf("commands = %+v", conf.Commands)
	}
}

func TestKubernetesConfigurationInTheClusterTargetsTheService(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	conf, err := newConfiguration(kubernetesApplication(&KubernetesConfiguration{
		Helm:   KubernetesHelm{Chart: "./chart"},
		Expose: KubernetesExposure{Service: "web", Port: 8080},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if conf.Kubernetes.Expose.Mode != KubernetesExposeCluster ||
		conf.Target != "http://web.{{kubernetes_namespace}}.svc.cluster.local:8080" {
		t.Fatalf("mode %s, target %s", conf.Kubernetes.Expose.Mode, conf.Target)
	}
}

func TestKubernetesConfigurationErrors(t *testing.T) {
	cases := map[string]*ApplicationConfiguration{
		"application.kubernetes (required":    kubernetesApplication(nil),
		"helm.chart (required)":               kubernetesApplication(&KubernetesConfiguration{Expose: KubernetesExposure{Service: "web", Port: 80}}),
		"expose.service and .port (required)": kubernetesApplication(&KubernetesConfiguration{Helm: KubernetesHelm{Chart: "c"}}),
		`expose.mode "ingress"`:               kubernetesApplication(&KubernetesConfiguration{Helm: KubernetesHelm{Chart: "c"}, Expose: KubernetesExposure{Service: "web", Port: 80, Mode: "ingress"}}),
	}
	for want, c := range cases {
		if _, err := newConfiguration(c); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
	unknown := kubernetesApplication(nil)
	unknown.Runtime = "nomad"
	if _, err := newConfiguration(unknown); err == nil || !strings.Contains(err.Error(), `runtime "nomad"`) {
		t.Errorf("unknown runtime: %v", err)
	}
}

func TestDNSName(t *testing.T) {
	for alias, want := range map[string]string{
		"brave_turing":            "brave-turing",
		"Brave_Turing2":           "brave-turing2",
		"_odd__name_":             "odd-name",
		"feature/login":           "feature-login",
		"v1.2.3":                  "v1-2-3",
		strings.Repeat("a", 70):   strings.Repeat("a", 63),
		"feature/new-header.v2!!": "feature-new-header-v2",
	} {
		if got := DNSName(alias); got != want {
			t.Errorf("DNSName(%q) = %q, want %q", alias, got, want)
		}
	}
}
