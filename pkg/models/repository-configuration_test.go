package models

import (
	"errors"
	"strings"
	"testing"
)

func TestParseRepositoryConfiguration(t *testing.T) {
	content := `
commands:
  start:
    - command: pnpm install
    - command: pnpm build
      working_dir: sub
    - command: /usr/bin/true
      working_dir: /tmp
    - command: pnpm exec vite preview --port {{port}}
      fire_and_forget: true
healthcheck:
  url: /ready
  retry_intervall: 2
forwards:
  - pattern: ^/api
    to: http://127.0.0.1:9000
  - protocol: tcp
    source_port: "5432"
    destination_host: db
    destination_port: "5432"
remote: https://example.com/other.git
roles:
  anonymous: [use]
`
	repository, warnings, err := ParseRepositoryConfiguration([]byte(content), "Docs/guide")
	if err != nil {
		t.Fatal(err)
	}
	dirs := []string{}
	for _, command := range repository.Commands.Start {
		dirs = append(dirs, command.WorkingDir)
	}
	if strings.Join(dirs, " ") != "./Docs/guide ./Docs/guide/sub /tmp ./Docs/guide" {
		t.Errorf("working dirs = %v", dirs)
	}
	if repository.Commands.Stop == nil || len(repository.Commands.Stop) != 0 {
		t.Errorf("stop = %#v: fire_and_forget needs none", repository.Commands.Stop)
	}
	if len(repository.Forwards) != 1 || repository.Forwards[0].Pattern != "^/api" {
		t.Errorf("forwards = %+v: the TCP one opens a port on Polo's host", repository.Forwards)
	}
	joined := strings.Join(warnings, "\n")
	for _, want := range []string{
		"remote is not taken from the repository",
		"roles is not taken from the repository",
		"forwards[1] is a TCP forward",
		"field retry_intervall not found",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("warnings lack %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "line ") {
		t.Errorf("the warnings name lines of Polo's own decoding:\n%s", joined)
	}
}

func TestParseRepositoryConfigurationRefuses(t *testing.T) {
	if _, _, err := ParseRepositoryConfiguration([]byte("applications:\n  - name: app\n"), ""); !errors.Is(err, ErrServerConfiguration) {
		t.Errorf("a configuration of Polo itself: %v", err)
	}
	if _, _, err := ParseRepositoryConfiguration([]byte("commands:\n  stop:\n    - command: 'true'\n"), ""); err == nil || !strings.Contains(err.Error(), "commands.start") {
		t.Errorf("commands without start: %v", err)
	}
	if _, _, err := ParseRepositoryConfiguration([]byte("commands:\n  start:\n    - command: make\n"), ""); err == nil || !strings.Contains(err.Error(), "commands.stop") {
		t.Errorf("start commands that leave nothing running, without stop: %v", err)
	}
	if _, _, err := ParseRepositoryConfiguration([]byte("- a list\n"), ""); err == nil {
		t.Error("a list is not a mapping of options")
	}
	if repository, _, err := ParseRepositoryConfiguration([]byte(""), ""); err != nil || repository.Commands != nil {
		t.Errorf("an empty file: %+v %v", repository, err)
	}
}

func TestApplyRepository(t *testing.T) {
	conf := ApplicationConfiguration{}
	conf.Commands = Commands{Start: []Command{{Command: "make"}}, Stop: []Command{{Command: "make stop"}}}
	conf.Healthcheck = Healthcheck{RequestConfiguration: RequestConfiguration{URL: "/", Status: 200, Method: "GET"}, MaxRetries: 5}
	conf.Target = "http://127.0.0.1:{{port}}"
	repository, _, err := ParseRepositoryConfiguration([]byte("commands:\n  start:\n    - command: serve\n      fire_and_forget: true\nhealthcheck:\n  url: /ready\n"), "")
	if err != nil {
		t.Fatal(err)
	}
	conf.ApplyRepository(repository)
	if len(conf.Commands.Start) != 1 || conf.Commands.Start[0].Command != "serve" || len(conf.Commands.Stop) != 0 {
		t.Errorf("commands = %+v: the file's replace the application's whole", conf.Commands)
	}
	if conf.Healthcheck.URL != "/ready" || conf.Healthcheck.Status != 200 || conf.Healthcheck.MaxRetries != 5 {
		t.Errorf("healthcheck = %+v: the file's url over the application's other fields", conf.Healthcheck)
	}
	if conf.Target != "http://127.0.0.1:{{port}}" {
		t.Errorf("target = %q", conf.Target)
	}
}

// The folder of the polo.yaml is the first of the paths as written, cleaned as NormalizePaths
// cleans them (which sorts them); an invalid one is skipped
func TestRepositoryFolderIsTheFirstPathAsWritten(t *testing.T) {
	cases := []struct {
		paths []string
		want  string
	}{
		{nil, ""},
		{[]string{"apps/web", "apps/lib"}, "apps/web"},
		{[]string{"./apps/web/", "apps/lib"}, "apps/web"},
		{[]string{"/etc", "../up", "apps/*", "apps/web"}, "apps/web"},
		{[]string{"."}, ""},
	}
	for _, c := range cases {
		if got := RepositoryFolder(c.paths); got != c.want {
			t.Errorf("RepositoryFolder(%q) = %q, want %q", c.paths, got, c.want)
		}
	}

	// Loaded: the configuration keeps the paths sorted, and the folder as written
	written := minimalConfiguration()
	written.Paths = []string{"apps/web", "apps/lib"}
	conf, err := NewApplicationConfiguration(written, testMutexBuilder)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(conf.Paths, ",") != "apps/lib,apps/web" || conf.RepositoryPath != "apps/web" {
		t.Fatalf("paths %v, repository path %q", conf.Paths, conf.RepositoryPath)
	}
}
