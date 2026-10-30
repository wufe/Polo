package auth

import (
	"errors"
	"testing"

	"github.com/wufe/polo/pkg/models"
)

// The last admin who may sign in stays one; an admin elsewhere (a token, the configuration) lets
// the ones of polo.db go
func TestTheLastAdminStays(t *testing.T) {
	a := newAuth(t, nil, models.AuthConfiguration{})
	simone, _ := a.CreateUser("simone", testPassword, Admin, false, "")
	builder := Builder
	disabled := true
	if _, err := a.UpdateUser(simone.ID, UserChange{Role: &builder}); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("demoted: %v", err)
	}
	if _, err := a.UpdateUser(simone.ID, UserChange{Disabled: &disabled}); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("disabled: %v", err)
	}
	if err := a.DeleteUser(simone.ID); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("deleted: %v", err)
	}
	other, _ := a.CreateUser("bob", testPassword, Admin, false, "")
	if _, err := a.UpdateUser(simone.ID, UserChange{Role: &builder}); err != nil {
		t.Fatalf("demoted with another admin: %v", err)
	}
	if err := a.DeleteUser(other.ID); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("the other one, now the last: %v", err)
	}

	hash, _ := HashPassword(testPassword)
	b := newAuth(t, nil, models.AuthConfiguration{Users: []models.AuthUser{{Name: "root", PasswordHash: hash, Role: "admin"}}})
	carol, _ := b.CreateUser("carol", testPassword, Admin, false, "")
	if err := b.DeleteUser(carol.ID); err != nil {
		t.Fatalf("deleted next to an admin of the configuration: %v", err)
	}
	if _, err := b.CreateUser("ROOT", testPassword, Viewer, false, ""); err == nil {
		t.Fatal("a user of polo.db with the name of one of the configuration")
	}
}
