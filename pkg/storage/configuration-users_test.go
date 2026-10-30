package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoveConfiguredUserKeepsTheRest(t *testing.T) {
	folder := t.TempDir()
	file := filepath.Join(folder, "polo.yml")
	os.WriteFile(file, []byte(`# Polo
global:
  port: 8888 # the manager
  auth:
    users:
      - name: Simone
        password_hash: $argon2id$v=19$a
        role: admin
      - name: bob
        password_hash: ${BOB_HASH}
applications:
  - name: app
    remote: https://example.com/app.git
`), 0640)
	link := filepath.Join(folder, "link.yml")
	os.Symlink(file, link)

	if err := RemoveConfiguredUser(link, "simone"); err != nil {
		t.Fatal(err)
	}
	content, _ := os.ReadFile(file)
	text := string(content)
	for _, kept := range []string{"# Polo", "# the manager", "name: bob", "${BOB_HASH}", "remote: https://example.com/app.git"} {
		if !strings.Contains(text, kept) {
			t.Fatalf("%q lost:\n%s", kept, text)
		}
	}
	if strings.Contains(text, "Simone") {
		t.Fatalf("the user is left:\n%s", text)
	}
	if info, _ := os.Lstat(link); info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link was replaced by a file")
	}
	if info, _ := os.Stat(file); info.Mode().Perm() != 0640 {
		t.Fatalf("mode %v", info.Mode().Perm())
	}
	// The last one: the list goes
	if err := RemoveConfiguredUser(file, "BOB"); err != nil {
		t.Fatal(err)
	}
	if content, _ := os.ReadFile(file); strings.Contains(string(content), "users") || !strings.Contains(string(content), "auth:") {
		t.Fatalf("after the last user:\n%s", content)
	}
	if err := RemoveConfiguredUser(file, "nobody"); err == nil {
		t.Fatal("removed a user who is not there")
	}
}
