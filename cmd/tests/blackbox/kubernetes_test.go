//go:build !windows

package blackbox

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

// fakeKubectl records its arguments; `get deployments` prints $FAKE_DEPLOYMENTS and
// `port-forward` runs the test application on the local port, as if forwarded
const fakeKubectl = `#!/bin/sh
echo "kubectl $*" >> "$FAKE_LOG"
case "$*" in
  *"create namespace"*) printf 'apiVersion: v1\nkind: Namespace\n' ;;
  *"apply --filename -"*) cat > /dev/null; echo "namespace configured" ;;
  *"get deployments"*) cat "$FAKE_DEPLOYMENTS" ;;
  *"port-forward"*)
    # The loop Polo keeps running stops with the test (Polo leaves it running when it exits)
    kill -0 "$TEST_PID" 2>/dev/null || kill 0
    port=$(echo "$*" | sed -n 's/.* \([0-9][0-9]*\):[0-9][0-9]*$/\1/p')
    exec "$TESTAPP" -port "$port" -label forwarded -ppid "$TEST_PID" ;;
esac
`

// fakeHelm records its arguments and the content of the value files
const fakeHelm = `#!/bin/sh
echo "helm $*" >> "$FAKE_LOG"
next=""
for arg in "$@"; do
  if [ "$next" = values ]; then echo "values $arg:" >> "$FAKE_LOG"; cat "$arg" >> "$FAKE_LOG"; fi
  next=""
  [ "$arg" = "--values" ] && next=values
done
exit 0
`

const availableDeployments = `{"items": [{"metadata": {"name": "web", "generation": 2},
  "spec": {"replicas": 1},
  "status": {"observedGeneration": 2, "replicas": 1, "updatedReplicas": 1, "availableReplicas": 1}}]}`

// fakeCluster starts Polo with helm and kubectl faked; applications is the applications
// section of its configuration, for a repository holding a chart. It returns the file
// where helm and kubectl write what they are asked.
func fakeCluster(t *testing.T, applications func(remote string) string) (*env, string) {
	t.Helper()
	_, testapp := polotest.Binaries(t)
	tools := t.TempDir()
	for name, script := range map[string]string{"kubectl": fakeKubectl, "helm": fakeHelm} {
		if err := os.WriteFile(filepath.Join(tools, name), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	calls := filepath.Join(tools, "calls.log")
	deployments := filepath.Join(tools, "deployments.json")
	os.WriteFile(deployments, []byte(availableDeployments), 0644)

	repo := polotest.NewRepository(t, map[string]string{"chart/Chart.yaml": "name: app\nversion: 0.1.0\n"})
	polo := polotest.StartWithEnv(t, []string{
		"POLO_KUBECTL=" + filepath.Join(tools, "kubectl"),
		"POLO_HELM=" + filepath.Join(tools, "helm"),
		"FAKE_LOG=" + calls,
		"FAKE_DEPLOYMENTS=" + deployments,
		"TESTAPP=" + testapp,
		fmt.Sprintf("TEST_PID=%d", os.Getpid()),
		// As the chart sets them in the cluster
		"POLO_KUBERNETES_SESSION_ROLE=polo-session",
		"POLO_KUBERNETES_SERVICE_ACCOUNT=polo-system:polo",
	}, func(port int, home string) string {
		return polotest.GlobalConfiguration(port, home) + applications(repo.Path)
	})
	return &env{t: t, polo: polo, repo: repo, testapp: testapp}, calls
}

// runtime: kubernetes, with helm and kubectl faked: what Polo asks the cluster, in order
func TestKubernetesRuntimeInstallsAReleasePerSession(t *testing.T) {
	t.Parallel()
	fixedSince(t, "the kubernetes runtime is new in v2")
	e, calls := fakeCluster(t, func(remote string) string {
		return fmt.Sprintf(`applications:
  - name: app
    remote: %s
    is_default: true
    runtime: kubernetes
    kubernetes:
      context: preview
      labels:
        team: web
      helm:
        chart: ./chart
        set:
          image.tag: "{{commit}}"
          host: "{{dns_name}}.preview.test"
        values_inline: |
          game:
            namespace: "{{kubernetes_namespace}}"
            ports: [{{port2}}, {{port3}}]
      ready:
        deployments: [web]
      expose:
        service: web
        port: 80
        mode: port-forward
    healthcheck:
      url: /health
      retry_interval: 0.5
      max_retries: 30
`, remote)
	})
	e.waitForApp("app")
	session := e.createSession("main", "app")
	uuid := session["uuid"].(string)
	e.waitForStatus(uuid, "started")
	alias := e.sessionByCheckout("main")["alias"].(string)
	dns := strings.ReplaceAll(alias, "_", "-")
	ns := "polo-" + dns
	commit := e.repo.Head("main")

	// Through the forwarded port
	client := e.polo.Client()
	e.polo.Do(client, http.MethodPost, "/_polo_/api/session/"+uuid+"/track", nil)
	if r := e.polo.Do(client, http.MethodGet, "/page", nil); !strings.Contains(string(r.Body), "forwarded") {
		t.Fatalf("proxied page: %d %s", r.StatusCode, r.Body)
	}

	read := func() string {
		data, _ := os.ReadFile(calls)
		return string(data)
	}
	// Polo binds itself the session role in the namespace, and nowhere else
	bind := "kubectl --context preview create rolebinding polo --namespace " + ns + " --clusterrole polo-session --serviceaccount polo-system:polo --dry-run=client --output yaml"
	expected := []string{
		"kubectl --context preview create namespace " + ns + " --dry-run=client --output yaml",
		"kubectl --context preview label namespace " + ns + " --overwrite app.kubernetes.io/managed-by=polo polo.dev/application=app polo.dev/commit=" + commit + " polo.dev/session=" + uuid + " team=web",
		bind,
		"helm --kube-context preview upgrade --install app ./chart --namespace " + ns + " --values ",
		" --set host=" + dns + ".preview.test --set image.tag=" + commit,
		"game:\n  namespace: \"" + ns + "\"\n  ports: [",
		"kubectl --context preview port-forward --namespace " + ns + " --address 127.0.0.1 service/web ",
		"kubectl --context preview get deployments --namespace " + ns + " --output json",
	}
	assertInOrder(t, read(), expected)
	// Each placeholder of the inline values got a port of its own
	if ports := regexp.MustCompile(`ports: \[(\d+), (\d+)\]`).FindStringSubmatch(read()); ports == nil || ports[1] == ports[2] {
		t.Fatalf("inline values without ports:\n%s", read())
	}
	// The other end of the pipe creating the namespace (the two run together)
	if !strings.Contains(read(), "kubectl --context preview apply --filename -\n") {
		t.Fatalf("the namespace was not applied:\n%s", read())
	}
	// The same for the role binding: both ends of a pipe log in either order
	if !strings.Contains(read(), "kubectl --context preview apply --filename - --server-side\n") {
		t.Fatalf("the role binding was not applied:\n%s", read())
	}

	// A restarted Polo binds the role again (one installed by an older chart had bound none)
	e.polo.Restart()
	e.waitForApp("app")
	e.waitForStatus(uuid, "started")
	polotest.Eventually(t, 10*time.Second, "the role to be bound again", func() bool {
		return strings.Count(read(), bind) == 2
	})

	// Deleting the session removes the release and the namespace, and stops the forward
	if r := e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/"+uuid, nil); r.StatusCode != http.StatusOK {
		t.Fatalf("DELETE: %d %s", r.StatusCode, r.Body)
	}
	polotest.Eventually(t, 15*time.Second, "the release to be removed", func() bool {
		return strings.Contains(read(), "kubectl --context preview delete namespace "+ns+" --ignore-not-found --wait=false")
	})
	assertInOrder(t, read(), []string{
		"helm --kube-context preview uninstall app --namespace " + ns,
		"kubectl --context preview delete namespace " + ns + " --ignore-not-found --wait=false",
	})
	port := int(session["port"].(float64))
	polotest.Eventually(t, 10*time.Second, "the port-forward to stop", func() bool {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 200*time.Millisecond)
		if err == nil {
			conn.Close()
			return false
		}
		return true
	})
}

// In the cluster, the target names the service in the namespace of the session: the log
// shows it once the namespace has its name (it showed {{kubernetes_namespace}})
func TestKubernetesClusterTargetIsLoggedWithItsNamespace(t *testing.T) {
	t.Parallel()
	fixedSince(t, "the kubernetes runtime is new in v2")
	e, _ := fakeCluster(t, func(remote string) string {
		return fmt.Sprintf(`applications:
  - name: app
    remote: %s
    is_default: true
    runtime: kubernetes
    kubernetes:
      helm:
        chart: ./chart
      expose:
        service: web
        port: 80
        mode: cluster
    healthcheck:
      retry_interval: 0.5
      max_retries: 120
`, remote)
	})
	e.waitForApp("app")
	uuid := e.createSession("main", "app")["uuid"].(string)
	ns := "polo-" + strings.ReplaceAll(e.sessionByCheckout("main")["alias"].(string), "_", "-")
	// Nothing answers at the service: the session keeps checking its health meanwhile
	target := "Session target is http://web." + ns + ".svc.cluster.local:80"
	polotest.Eventually(t, 15*time.Second, "the target in the logs", func() bool {
		return e.logsContain(uuid, target)
	})
	if e.logsContain(uuid, "{{") {
		t.Fatalf("a placeholder in the logs:\n%s", strings.Join(e.sessionLogs(uuid), "\n"))
	}
	e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/"+uuid, nil)
}

// assertInOrder checks that log contains the lines starting with expected, in that order
func assertInOrder(t *testing.T, log string, expected []string) {
	t.Helper()
	rest := log
	for _, line := range expected {
		i := strings.Index(rest, line)
		if i < 0 {
			t.Fatalf("missing, or out of order: %q\nin:\n%s", line, log)
		}
		rest = rest[i+len(line):]
	}
}

// demoChart serves a page naming its commit, from nginx
const demoChart = `apiVersion: v1
kind: ConfigMap
metadata:
  name: web-content
data:
  index.html: |
    <!doctype html><html><head><title>Demo on Kubernetes</title></head>
    <body style="font-family: sans-serif; padding: 2rem">
    <h1>Demo app on Kubernetes</h1>
    <p>Branch <b>{{ .Values.branch }}</b>, commit <code>{{ .Values.commit }}</code>,
    namespace <code>{{ .Release.Namespace }}</code></p>
    </body></html>
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
spec:
  replicas: 1
  selector:
    matchLabels: { app: web }
  template:
    metadata:
      labels: { app: web }
    spec:
      containers:
        - name: nginx
          image: nginxinc/nginx-unprivileged:1.29-alpine
          imagePullPolicy: IfNotPresent
          ports: [{ containerPort: 8080 }]
          readinessProbe:
            httpGet: { path: /, port: 8080 }
            periodSeconds: 2
          volumeMounts:
            - { name: content, mountPath: /usr/share/nginx/html }
      volumes:
        - name: content
          configMap: { name: web-content }
---
apiVersion: v1
kind: Service
metadata:
  name: web
spec:
  selector: { app: web }
  ports: [{ port: 80, targetPort: 8080 }]
`

// POLO_TEST_KUBECONFIG=/path/to/kubeconfig (a disposable cluster: kind create cluster):
// a session installed, served and removed on a real cluster
func TestKubernetesRuntimeOnARealCluster(t *testing.T) {
	t.Parallel()
	fixedSince(t, "the kubernetes runtime is new in v2")
	kubeconfig := os.Getenv("POLO_TEST_KUBECONFIG")
	if kubeconfig == "" {
		t.Skip("POLO_TEST_KUBECONFIG names no cluster")
	}
	repo := polotest.NewRepository(t, map[string]string{
		"chart/Chart.yaml":         "apiVersion: v2\nname: demo\nversion: 0.1.0\n",
		"chart/values.yaml":        "commit: unknown\nbranch: unknown\n",
		"chart/templates/app.yaml": demoChart,
	})
	polo := polotest.Start(t, func(port int, home string) string {
		return polotest.GlobalConfiguration(port, home) + fmt.Sprintf(`applications:
  - name: app
    remote: %s
    is_default: true
    runtime: kubernetes
    kubernetes:
      kubeconfig: %s
      helm:
        chart: ./chart
        set:
          commit: "{{commit}}"
        values_inline: |
          branch: "{{dns_name}}"
      expose:
        service: web
        port: 80
        mode: port-forward
    healthcheck:
      url: /
      retry_interval: 1
      max_retries: 240
    startup:
      timeout: 300
`, repo.Path, kubeconfig)
	})
	e := &env{t: t, polo: polo, repo: repo}
	e.waitForApp("app")
	uuid := e.createSession("main", "app")["uuid"].(string)
	polotest.Eventually(t, 5*time.Minute, "the session to start", func() bool {
		return e.sessionStatus(uuid)["status"] == "started"
	})
	client := e.polo.Client()
	e.polo.Do(client, http.MethodPost, "/_polo_/api/session/"+uuid+"/track", nil)
	if r := e.polo.Do(client, http.MethodGet, "/", nil); !strings.Contains(string(r.Body), e.repo.Head("main")) {
		t.Fatalf("page: %d %s", r.StatusCode, r.Body)
	}
	dns := strings.ReplaceAll(e.sessionByCheckout("main")["alias"].(string), "_", "-")
	if r := e.polo.Do(client, http.MethodGet, "/", nil); !strings.Contains(string(r.Body), "<b>"+dns+"</b>") {
		t.Fatalf("inline values did not reach the chart: %s", r.Body)
	}
	ns := "polo-" + dns
	if r := e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/"+uuid, nil); r.StatusCode != http.StatusOK {
		t.Fatalf("DELETE: %d", r.StatusCode)
	}
	polotest.Eventually(t, 2*time.Minute, "the namespace to go", func() bool {
		out, err := exec.Command("kubectl", "--kubeconfig", kubeconfig, "get", "namespace", ns, "--ignore-not-found", "--output", "name").Output()
		return err == nil && strings.TrimSpace(string(out)) == ""
	})
}
