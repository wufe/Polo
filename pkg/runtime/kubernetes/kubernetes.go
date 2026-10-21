// Package kubernetes runs each session as a Helm release in a namespace of its own.
//
// It drives the helm and kubectl command-line tools (they must be on the PATH): every
// step shows up in the session logs like a start command, and Polo stays one small
// binary. Polo reaches the session through a service: by its cluster DNS name when
// Polo runs in the cluster, through `kubectl port-forward` (kept alive in the
// background, on the port of the session) otherwise.
package kubernetes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wufe/polo/pkg/execution"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/runtime"
)

// Labels Polo puts on the namespaces of its sessions
const (
	LabelManagedBy   = "app.kubernetes.io/managed-by"
	LabelApplication = "polo.dev/application"
	LabelSession     = "polo.dev/session"
	LabelCommit      = "polo.dev/commit"
)

// Runtime is the kubernetes runtime
type Runtime struct {
	shell    runtime.Runtime
	commands runtime.Commands
	runner   execution.CommandRunner
	kubectl  string
	helm     string
	// sessionRole is the ClusterRole Polo binds to serviceAccount (namespace:name) in the
	// namespace of each session: in the cluster (the chart sets both), it may do nothing else
	sessionRole    string
	serviceAccount string
	// uninstalled are the sessions stopped already: cleaning them does not uninstall again
	uninstalled sync.Map
}

// New returns the kubernetes runtime: shell runs the commands of the configuration
// on this host (to build and push images, for example) before the release is installed
// and after it is removed; commands runs helm and kubectl into the session logs;
// runner runs the quiet ones (readiness checks).
func New(shell runtime.Runtime, commands runtime.Commands, runner execution.CommandRunner) *Runtime {
	return &Runtime{
		shell:    shell,
		commands: commands,
		runner:   runner,
		kubectl:  envOr("POLO_KUBECTL", "kubectl"),
		helm:     envOr("POLO_HELM", "helm"),

		sessionRole:    os.Getenv("POLO_KUBERNETES_SESSION_ROLE"),
		serviceAccount: os.Getenv("POLO_KUBERNETES_SERVICE_ACCOUNT"),
	}
}

func envOr(key string, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func configuration(session *models.Session) *models.KubernetesConfiguration {
	if k := session.GetConfiguration().Kubernetes; k != nil {
		return k
	}
	return &models.KubernetesConfiguration{}
}

// clusterFlags are the flags choosing the cluster, for kubectl or for helm
func clusterFlags(k *models.KubernetesConfiguration, helm bool) []string {
	flags := []string{}
	if k.Kubeconfig != "" {
		flags = append(flags, "--kubeconfig", k.Kubeconfig)
	}
	if k.Context != "" {
		if helm {
			flags = append(flags, "--kube-context", k.Context)
		} else {
			flags = append(flags, "--context", k.Context)
		}
	}
	return flags
}

// namespace returns the namespace of the session, setting the variables naming it
func namespace(session *models.Session) string {
	if ns, ok := session.GetVariable("kubernetes_namespace"); ok && ns != "" {
		return ns
	}
	session.SetVariable("dns_name", models.DNSName(session.Alias))
	ns := models.DNSName(session.ApplyVariables(configuration(session).Namespace))
	session.SetVariable("kubernetes_namespace", ns)
	return ns
}

// namesTheSession tells whether text has the placeholders this runtime sets when it starts
func namesTheSession(text string) bool {
	for _, variable := range []string{"dns_name", "kubernetes_namespace", "kubernetes_release"} {
		if strings.Contains(text, "{{"+variable+"}}") {
			return true
		}
	}
	return false
}

// run runs a command line into the session logs, from the folder of the session;
// with continueOnError a failure is logged only
func (r *Runtime) run(ctx context.Context, session *models.Session, args []string, continueOnError bool) error {
	err := r.commands.ExecCommand(ctx, &models.Command{Command: shellJoin(args)}, session)
	if err != nil && continueOnError {
		session.LogWarn([]byte(fmt.Sprintf("%s (going on)", err)))
		return nil
	}
	return err
}

func (r *Runtime) Start(ctx context.Context, session *models.Session, hooks runtime.StartHooks) error {
	k := configuration(session)
	conf := session.GetConfiguration()

	// Host commands first (an image to build): the healthcheck waits for the release
	if !hooks.FromServing {
		if err := r.shell.Start(ctx, session, runtime.StartHooks{StepDone: hooks.StepDone}); err != nil {
			return err
		}
	}

	ns := namespace(session)
	release := session.ApplyVariables(k.Helm.Release)
	session.SetVariable("kubernetes_release", release)
	r.uninstalled.Delete(session.UUID)
	// A target naming the namespace (the service in the cluster) was not logged by the build
	if namesTheSession(conf.Target) {
		session.LogInfo([]byte(fmt.Sprintf("Session target is %s", session.GetTarget())))
	}
	if err := hooks.Serving(); err != nil {
		return err
	}
	session.LogInfo([]byte(fmt.Sprintf("Installing release %s in namespace %s", release, ns)))

	kubectl := append([]string{r.kubectl}, clusterFlags(k, false)...)
	// Idempotent (a retried session finds its namespace there)
	create := shellJoin(append(append([]string{}, kubectl...), "create", "namespace", ns, "--dry-run=client", "--output", "yaml")) +
		" | " + shellJoin(append(append([]string{}, kubectl...), "apply", "--filename", "-"))
	if err := r.commands.ExecCommand(ctx, &models.Command{Command: create}, session); err != nil {
		return err
	}
	labels := map[string]string{
		LabelManagedBy:   "polo",
		LabelApplication: models.DNSName(conf.ID),
		LabelSession:     session.UUID,
		LabelCommit:      session.CommitID,
	}
	for key, value := range k.Labels {
		labels[key] = session.ApplyVariables(value)
	}
	label := append(append([]string{}, kubectl...), "label", "namespace", ns, "--overwrite")
	for _, key := range sortedKeys(labels) {
		label = append(label, key+"="+labels[key])
	}
	if err := r.run(ctx, session, label, false); err != nil {
		return err
	}
	if err := r.bind(ctx, session, k, ns); err != nil {
		return err
	}
	hooks.Done()

	helm := append([]string{r.helm}, clusterFlags(k, true)...)
	install := append(append([]string{}, helm...), "upgrade", "--install", release, session.ApplyVariables(k.Helm.Chart), "--namespace", ns)
	if k.Helm.Version != "" {
		install = append(install, "--version", k.Helm.Version)
	}
	for _, values := range k.Helm.Values {
		install = append(install, "--values", session.ApplyVariables(values))
	}
	if k.Helm.ValuesInline != "" {
		file, err := r.writeInlineValues(ctx, session, k.Helm.ValuesInline)
		if err != nil {
			return err
		}
		install = append(install, "--values", file)
	}
	for _, key := range sortedKeys(k.Helm.Set) {
		install = append(install, "--set", key+"="+session.ApplyVariables(k.Helm.Set[key]))
	}
	if err := r.run(ctx, session, install, false); err != nil {
		return err
	}
	hooks.Done()

	if k.Expose.Mode == models.KubernetesExposePortForward {
		if err := r.portForward(ctx, session, k, ns); err != nil {
			return err
		}
	}
	// Readiness is the healthcheck's job (Probe)
	hooks.Healthcheck()
	return nil
}

// bind gives Polo the session role in the namespace of the session (nothing to do when
// no role is set: outside the cluster, with the credentials of a kubeconfig). Applied
// server-side, it needs no right to read role bindings, and a retried session finds it there.
func (r *Runtime) bind(ctx context.Context, session *models.Session, k *models.KubernetesConfiguration, ns string) error {
	if r.sessionRole == "" || r.serviceAccount == "" {
		return nil
	}
	kubectl := append([]string{r.kubectl}, clusterFlags(k, false)...)
	create := append(append([]string{}, kubectl...), "create", "rolebinding", "polo", "--namespace", ns,
		"--clusterrole", r.sessionRole, "--serviceaccount", r.serviceAccount, "--dry-run=client", "--output", "yaml")
	apply := append(append([]string{}, kubectl...), "apply", "--filename", "-", "--server-side")
	return r.commands.ExecCommand(ctx, &models.Command{Command: shellJoin(create) + " | " + shellJoin(apply)}, session)
}

// inlineValuesDelimiter ends the here-document writing the inline values
const inlineValuesDelimiter = "POLO_INLINE_VALUES"

// writeInlineValues writes the inline values next to the session folder. It goes through a
// command, so its placeholders get what commands get: {{portN}} allocates a free port.
func (r *Runtime) writeInlineValues(ctx context.Context, session *models.Session, values string) (string, error) {
	file := filepath.Join(filepath.Dir(session.Folder), fmt.Sprintf(".polo-values-%s.yaml", session.UUID))
	if strings.Contains(values, inlineValuesDelimiter) {
		return "", fmt.Errorf("kubernetes.helm.values_inline may not contain %s", inlineValuesDelimiter)
	}
	write := fmt.Sprintf("cat > %s <<'%s'\n%s\n%s", shellQuote(file), inlineValuesDelimiter, strings.TrimRight(values, "\n"), inlineValuesDelimiter)
	if err := r.commands.ExecCommand(ctx, &models.Command{Command: write}, session); err != nil {
		return "", err
	}
	return file, nil
}

// portForward keeps `kubectl port-forward` running in the background, from the port
// of the session to the service: it exits whenever its pod goes away, so it runs in a loop
func (r *Runtime) portForward(ctx context.Context, session *models.Session, k *models.KubernetesConfiguration, ns string) error {
	forward := append(append([]string{r.kubectl}, clusterFlags(k, false)...),
		"port-forward", "--namespace", ns, "--address", "127.0.0.1",
		"service/"+k.Expose.Service, fmt.Sprintf("%d:%d", session.Port, k.Expose.Port))
	loop := fmt.Sprintf("while true; do %s; sleep 1; done", shellJoin(forward))
	return r.commands.ExecCommand(ctx, &models.Command{Command: loop, FireAndForget: true}, session)
}

// deployments is what Probe reads of `kubectl get deployments -o json`
type deployments struct {
	Items []struct {
		Metadata struct {
			Name       string `json:"name"`
			Generation int64  `json:"generation"`
		} `json:"metadata"`
		Spec struct {
			Replicas *int32 `json:"replicas"`
		} `json:"spec"`
		Status struct {
			ObservedGeneration int64 `json:"observedGeneration"`
			Replicas           int32 `json:"replicas"`
			UpdatedReplicas    int32 `json:"updatedReplicas"`
			AvailableReplicas  int32 `json:"availableReplicas"`
		} `json:"status"`
	} `json:"items"`
}

// Probe checks that the deployments are rolled out and available, then (healthcheck
// enabled) that the service answers through the target
func (r *Runtime) Probe(ctx context.Context, session *models.Session, target *url.URL) (bool, error) {
	k := configuration(session)
	args := append(clusterFlags(k, false), "get", "deployments", "--namespace", namespace(session), "--output", "json")
	var stdout bytes.Buffer
	var stderr strings.Builder
	err := r.runner.ExecCmds(ctx, func(line *execution.StdLine) {
		if line.Type == execution.StdTypeOut {
			stdout.WriteString(line.Line + "\n")
		} else {
			stderr.WriteString(line.Line + " ")
		}
	}, exec.Command(r.kubectl, args...))
	if err != nil {
		return false, fmt.Errorf("kubectl get deployments: %v %s", err, strings.TrimSpace(stderr.String()))
	}
	var list deployments
	if err := json.Unmarshal(stdout.Bytes(), &list); err != nil {
		return false, fmt.Errorf("kubectl get deployments: %w", err)
	}
	found := map[string]bool{}
	for _, d := range list.Items {
		found[d.Metadata.Name] = true
		if len(k.Ready.Deployments) > 0 && !contains(k.Ready.Deployments, d.Metadata.Name) {
			continue
		}
		replicas := int32(1)
		if d.Spec.Replicas != nil {
			replicas = *d.Spec.Replicas
		}
		if d.Status.ObservedGeneration < d.Metadata.Generation ||
			d.Status.UpdatedReplicas < replicas || d.Status.AvailableReplicas < replicas {
			return false, fmt.Errorf("deployment %s: %d/%d available", d.Metadata.Name, d.Status.AvailableReplicas, replicas)
		}
	}
	for _, name := range k.Ready.Deployments {
		if !found[name] {
			return false, fmt.Errorf("deployment %s not found", name)
		}
	}
	if !session.GetConfiguration().Healthcheck.IsEnabled() {
		return true, nil
	}
	return r.shell.Probe(ctx, session, target)
}

// Stop removes the release and its namespace, then runs the stop commands on this host
func (r *Runtime) Stop(ctx context.Context, session *models.Session) error {
	if err := r.uninstall(ctx, session); err != nil {
		return err
	}
	return r.shell.Stop(ctx, session)
}

func (r *Runtime) uninstall(ctx context.Context, session *models.Session) error {
	k := configuration(session)
	ns := namespace(session)
	release := session.ApplyVariables(k.Helm.Release)
	// The port-forward first: it would keep looking for the pods
	r.commands.StopBackground(session)
	// It fails when the release is not there (a failed start): the namespace goes anyway
	uninstall := append(append([]string{r.helm}, clusterFlags(k, true)...), "uninstall", release, "--namespace", ns)
	r.run(ctx, session, uninstall, true)
	os.Remove(filepath.Join(filepath.Dir(session.Folder), fmt.Sprintf(".polo-values-%s.yaml", session.UUID)))
	// Whatever the chart did not own goes with the namespace
	remove := append(append([]string{r.kubectl}, clusterFlags(k, false)...), "delete", "namespace", ns, "--ignore-not-found", "--wait=false")
	if err := r.run(ctx, session, remove, false); err != nil {
		return err
	}
	r.uninstalled.Store(session.UUID, struct{}{})
	return nil
}

// Clean removes what a failed start left in the cluster, then runs the clean commands
func (r *Runtime) Clean(ctx context.Context, session *models.Session) error {
	_, installed := session.GetVariable("kubernetes_namespace")
	if _, stopped := r.uninstalled.LoadAndDelete(session.UUID); installed && !stopped {
		if err := r.uninstall(ctx, session); err != nil {
			return err
		}
		r.uninstalled.Delete(session.UUID)
	}
	return r.shell.Clean(ctx, session)
}

// Resume binds the session role again (a Polo installed by an older chart had rights in
// every namespace, and bound none), then follows the port-forward again (and whatever the
// start commands left running)
func (r *Runtime) Resume(session *models.Session) {
	if ns, ok := session.GetVariable("kubernetes_namespace"); ok && ns != "" {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		if err := r.bind(ctx, session, configuration(session), ns); err != nil {
			session.LogWarn([]byte(fmt.Sprintf("Polo could not bind its role in namespace %s: %s", ns, err)))
		}
		cancel()
	}
	r.shell.Resume(session)
}

func contains(list []string, value string) bool {
	for _, v := range list {
		if v == value {
			return true
		}
	}
	return false
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// shellJoin quotes args for /bin/sh
func shellJoin(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = shellQuote(arg)
	}
	return strings.Join(quoted, " ")
}

func shellQuote(arg string) string {
	if arg != "" && strings.Trim(arg, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./:=,@%+") == "" {
		return arg
	}
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}
