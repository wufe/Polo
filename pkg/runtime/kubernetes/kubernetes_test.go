package kubernetes

import (
	"os/exec"
	"testing"
)

func TestShellJoinQuotesForTheShell(t *testing.T) {
	args := []string{"helm", "--set", "title=it's a test", "--set", "host=brave-turing.preview.test", "", "a;b", "$HOME"}
	joined := shellJoin(args)
	want := `helm --set 'title=it'\''s a test' --set host=brave-turing.preview.test '' 'a;b' '$HOME'`
	if joined != want {
		t.Fatalf("shellJoin = %s", joined)
	}
	// The shell gives the arguments back as they were
	out, err := exec.Command("/bin/sh", "-c", "printf '%s\\n' "+shellJoin(args[1:])).Output()
	if err != nil {
		t.Fatal(err)
	}
	expected := ""
	for _, arg := range args[1:] {
		expected += arg + "\n"
	}
	if string(out) != expected {
		t.Fatalf("round trip = %q", out)
	}
}
