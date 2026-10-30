package commands

import (
	"bytes"
	"strings"
	"testing"

	"github.com/wufe/polo/pkg/auth"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/storage"
)

func run(t *testing.T, input string, args ...string) (int, bool, string, string) {
	t.Helper()
	var out, errs bytes.Buffer
	code, ok := Run(args, IO{In: strings.NewReader(input), Out: &out, Err: &errs})
	return code, ok, out.String(), errs.String()
}

func TestOtherArgumentsStartTheServer(t *testing.T) {
	for _, args := range [][]string{nil, {}, {"--port", "8080"}, {"serve"}} {
		if _, ok, _, _ := run(t, "", args...); ok {
			t.Errorf("%v ran a command", args)
		}
	}
}

func TestHashPassword(t *testing.T) {
	code, ok, out, _ := run(t, "correct horse battery\n", "hash-password")
	if !ok || code != 0 {
		t.Fatalf("code %d", code)
	}
	if _, err := auth.ParsePasswordHash(strings.TrimSpace(out)); err != nil {
		t.Fatalf("printed %q: %v", out, err)
	}
	if code, _, _, errs := run(t, "short\n", "hash-password"); code != 1 || !strings.Contains(errs, "10 characters") {
		t.Fatalf("a short password: %d %q", code, errs)
	}
}

func TestUsersCommands(t *testing.T) {
	folder := t.TempDir()
	if code, _, _, errs := run(t, "", "users", "list", "--folder", folder); code != 1 || !strings.Contains(errs, "no polo.db") {
		t.Fatalf("without polo.db: %d %q", code, errs)
	}
	storage.NewDB(folder, logging.Discard()).Close()

	if code, _, out, errs := run(t, "correct horse battery\n", "users", "add", "simone", "--role", "admin", "--folder", folder); code != 0 || !strings.Contains(out, "simone added (admin)") {
		t.Fatalf("add: %d %q %q", code, out, errs)
	}
	if code, _, _, errs := run(t, "correct horse battery\n", "users", "add", "--folder", folder, "Simone"); code != 1 || !strings.Contains(errs, "another user has that name") {
		t.Fatalf("add twice: %d %q", code, errs)
	}
	if code, _, _, _ := run(t, "correct horse battery\n", "users", "add", "bob", "--role", "root", "--folder", folder); code != 1 {
		t.Fatal("a user with an unknown role")
	}
	code, _, out, _ := run(t, "", "users", "list", "--folder", folder)
	if code != 0 || !strings.Contains(out, "simone") || !strings.Contains(out, "admin") {
		t.Fatalf("list: %d %q", code, out)
	}

	database, _ := storage.OpenDB(folder)
	before, _ := auth.NewUsers(database).ByName("simone")
	database.Close()
	if code, _, out, errs := run(t, "another long password\n", "users", "reset-password", "simone", "--folder", folder); code != 0 || !strings.Contains(out, "new password") {
		t.Fatalf("reset-password: %d %q %q", code, out, errs)
	}
	database, _ = storage.OpenDB(folder)
	defer database.Close()
	after, _ := auth.NewUsers(database).ByName("simone")
	if after.PasswordHash == before.PasswordHash || after.Stamp == before.Stamp {
		t.Fatal("the password or the stamp did not change")
	}
	if code, _, _, errs := run(t, "another long password\n", "users", "reset-password", "nobody", "--folder", folder); code != 1 || !strings.Contains(errs, "no user named nobody") {
		t.Fatalf("reset-password of nobody: %d %q", code, errs)
	}
}
