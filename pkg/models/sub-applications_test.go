package models

import (
	"strings"
	"sync"
	"testing"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/utils"
	"gopkg.in/yaml.v2"
)

const templateYAML = `
name: reverse - viz
remote: https://ibis.example.com/git/ue
credentials:
  password: ${GIT_KEY}
default_hosts:
  - ${guide}.viz.example.com
is_default: true
commands:
  start:
    - command: pnpm install --ignore-scripts
      working_dir: ./${folder}
    - command: echo $${HOME} ${HOME}
      fire_and_forget: true
roles:
  anonymous: [use, watch]
sub_applications:
  pattern: ^Docs/(?P<guide>[^/]+)$
  exclude:
    - ^Docs/tools$
  name: reverse - viz - ${guide}
  applications:
    Docs/reversenet:
      roles:
        anonymous: [use]
      default_hosts:
        - net.example.com
    Docs/nowhere/deep: {}
`

func parseTemplate(t *testing.T, content string) (*ApplicationTemplate, *ApplicationBuilder, error) {
	t.Helper()
	var conf ApplicationConfiguration
	if err := yaml.Unmarshal([]byte(content), &conf); err != nil {
		t.Fatal(err)
	}
	var raw yaml.MapSlice
	if err := yaml.Unmarshal([]byte(content), &raw); err != nil {
		t.Fatal(err)
	}
	builder := NewApplicationBuilder(func() utils.RWLocker { return &sync.RWMutex{} }, logging.Discard())
	template, err := NewApplicationTemplate(&conf, raw, builder)
	return template, builder, err
}

func TestATemplateMakesAnApplicationOfEachFolder(t *testing.T) {
	template, builder, err := parseTemplate(t, templateYAML)
	if err != nil {
		t.Fatal(err)
	}
	warnings := strings.Join(template.Warnings, "\n")
	if !strings.Contains(warnings, "is_default is left out") || !strings.Contains(warnings, "Docs/nowhere/deep is not a folder the pattern matches") {
		t.Errorf("warnings:\n%s", warnings)
	}
	matches, excluded := template.Match([]string{"Docs", "Docs/tools", "Docs/reversenet", "Docs/mount-tour", "Docs/mount-tour/src", "README"})
	if len(matches) != 2 || matches[0].Folder != "Docs/mount-tour" || matches[1].Folder != "Docs/reversenet" || strings.Join(excluded, ",") != "Docs/tools" {
		t.Fatalf("matches = %+v, excluded = %v", matches, excluded)
	}
	if matches[0].Captures["guide"] != "mount-tour" || matches[0].Captures["1"] != "mount-tour" || matches[0].Captures["folder"] != "Docs/mount-tour" {
		t.Errorf("captures = %v", matches[0].Captures)
	}

	tour, _, err := template.Build(matches[0], builder)
	if err != nil {
		t.Fatal(err)
	}
	if tour.Name != "reverse - viz - mount-tour" || tour.Template != "reverse - viz" || tour.Folder != "Docs/mount-tour" || tour.IsDefault {
		t.Errorf("tour = %s %s %s default:%v", tour.Name, tour.Template, tour.Folder, tour.IsDefault)
	}
	if strings.Join(tour.DefaultHosts, ",") != "mount-tour.viz.example.com" || strings.Join(tour.Paths, ",") != "Docs/mount-tour" {
		t.Errorf("hosts = %v, paths = %v", tour.DefaultHosts, tour.Paths)
	}
	if tour.Commands.Start[0].WorkingDir != "./Docs/mount-tour" || tour.Commands.Start[1].Command != "echo $${HOME} ${HOME}" {
		t.Errorf("commands = %+v", tour.Commands.Start)
	}
	if tour.Credentials == nil || tour.Credentials.Password != "${GIT_KEY}" {
		t.Errorf("credentials = %+v: the secret stays a variable", tour.Credentials)
	}
	if strings.Join(tour.Roles["anonymous"], ",") != "use,watch" {
		t.Errorf("roles of the tour = %v", tour.Roles)
	}

	// Its own options, over the template's: the roles role by role, the rest replaced
	net, _, err := template.Build(matches[1], builder)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(net.Roles["anonymous"], ",") != "use" || strings.Join(net.DefaultHosts, ",") != "net.example.com" {
		t.Errorf("reversenet: roles %v, hosts %v", net.Roles, net.DefaultHosts)
	}
}

func TestTemplatesThatCannotMakeApplications(t *testing.T) {
	base := "name: t\nremote: https://example.com/r\ncommands:\n  start:\n    - command: serve\n      fire_and_forget: true\n"
	cases := map[string]string{
		"sub_applications:\n  name: x - ${1}\n":                                                                                  "pattern (required)",
		"sub_applications:\n  pattern: ^(a\n  name: x\n":                                                                         "not a valid regex",
		"sub_applications:\n  pattern: ^apps/([^/]+)$\n":                                                                         "sub_applications.name (required)",
		"sub_applications:\n  pattern: ^(?P<folder>apps)$\n  name: x\n":                                                          "cannot be named folder",
		"sub_applications:\n  pattern: ^apps/([^/]+)$\n  name: x\nmax_concurrent_sessions: -1\nrecycle:\n  replace: sometimes\n": "would be left out",
	}
	for extra, want := range cases {
		if _, _, err := parseTemplate(t, base+extra); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", extra, err, want)
		}
	}
	remote := "name: t\nremote: https://example.com/${1}\ncommands:\n  start:\n    - command: serve\n      fire_and_forget: true\nsub_applications:\n  pattern: ^apps/([^/]+)$\n  name: x ${1}\n"
	if _, _, err := parseTemplate(t, remote); err == nil || !strings.Contains(err.Error(), "remote cannot hold") {
		t.Errorf("a remote with a placeholder: %v", err)
	}
}

func TestATemplateWarnsOfAPlaceholderWithoutGroup(t *testing.T) {
	template, _, err := parseTemplate(t, "name: t\nremote: https://example.com/r\ndefault_hosts:\n  - ${letter}.example.com\ncommands:\n  start:\n    - command: echo ${HOME}\n      fire_and_forget: true\nsub_applications:\n  pattern: ^apps/(?P<app>[^/]+)$\n  name: x ${app}\n")
	if err != nil {
		t.Fatal(err)
	}
	warnings := strings.Join(template.Warnings, "\n")
	if !strings.Contains(warnings, "default_hosts holds ${letter}: the pattern has no group of that name") || strings.Contains(warnings, "HOME") {
		t.Errorf("warnings:\n%s", warnings)
	}
}

// A folder may keep a name of its own (an application it replaces, its notes): the tester and the
// names of the template say it too
func TestAFolderKeepsANameOfItsOwn(t *testing.T) {
	template, builder, err := parseTemplate(t, "name: t\nremote: https://example.com/r\ncommands:\n  start:\n    - command: serve\n      fire_and_forget: true\nsub_applications:\n  pattern: ^apps/(?P<app>[^/]+)$\n  name: x ${app}\n  applications:\n    apps/web:\n      name: the web of ${app}\n")
	if err != nil {
		t.Fatal(err)
	}
	matches, _ := template.Match([]string{"apps/api", "apps/web"})
	built, _, err := template.Build(matches[1], builder)
	if err != nil {
		t.Fatal(err)
	}
	if template.NameOf(matches[0]) != "x api" || template.NameOf(matches[1]) != "the web of web" || built.Name != "the web of web" {
		t.Errorf("names: %q, %q, built %q", template.NameOf(matches[0]), template.NameOf(matches[1]), built.Name)
	}
}
