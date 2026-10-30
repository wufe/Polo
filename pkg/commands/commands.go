// Package commands are the subcommands of polo, which manage its users from the machine it runs
// on: the way back in when the admin's password is lost. Without one of them polo starts the
// server, whatever its arguments, as it always did.
package commands

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/wufe/polo/pkg/auth"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/utils"
	"golang.org/x/term"
)

const usage = `Usage:
  polo                                     start Polo
  polo hash-password                       print the hash of a password, for global.auth.users
  polo users list                          list the users of polo.db
  polo users add <name> [--role <role>]    add a user (role: admin, builder or viewer; builder by default)
  polo users reset-password <name>         give a user a new password (it signs them out everywhere)

The users commands read polo.db in Polo's folder (POLO_CWD, else the executable's): --folder names another.
Passwords are asked on the terminal, or read from the first line of the input.
`

// IO is where a command reads and writes: the process's, or the tests'
type IO struct {
	In  io.Reader
	Out io.Writer
	Err io.Writer
}

// Run runs the subcommand args name: ok is false when they name none (the server starts)
func Run(args []string, io IO) (code int, ok bool) {
	if len(args) == 0 {
		return 0, false
	}
	var err error
	switch args[0] {
	case "hash-password":
		err = hashPassword(io)
	case "users":
		err = users(args[1:], io)
	case "help", "--help", "-h":
		fmt.Fprint(io.Out, usage)
	default:
		return 0, false
	}
	if err != nil {
		fmt.Fprintf(io.Err, "polo: %s\n", err)
		return 1, true
	}
	return 0, true
}

var errUsage = errors.New("see polo help")

func hashPassword(io IO) error {
	password, err := newPassword(io)
	if err != nil {
		return err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	fmt.Fprintln(io.Out, hash)
	return nil
}

func users(args []string, io IO) error {
	if len(args) == 0 {
		fmt.Fprint(io.Err, usage)
		return errUsage
	}
	flags := flag.NewFlagSet("polo users "+args[0], flag.ContinueOnError)
	flags.SetOutput(io.Err)
	folder := flags.String("folder", utils.DetectEnvironment().GetExecutableFolder(), "Polo's folder, where polo.db is")
	role := flags.String("role", "builder", "admin, builder or viewer")
	// The name may come before the flags or after them
	name, rest := "", args[1:]
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		name, rest = rest[0], rest[1:]
	}
	if err := flags.Parse(rest); err != nil {
		return errUsage
	}
	if name == "" && flags.NArg() > 0 {
		name = flags.Arg(0)
	}
	database, err := storage.OpenDB(*folder)
	if err != nil {
		return err
	}
	defer database.Close()
	users := auth.NewUsers(database)

	switch args[0] {
	case "list":
		table := tabwriter.NewWriter(io.Out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(table, "NAME\tROLE\tSTATE\tCREATED")
		for _, user := range users.List() {
			state := "enabled"
			if user.Disabled {
				state = "disabled"
			}
			fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", user.Name, user.Role, state, user.CreatedAt.Format("2006-01-02 15:04"))
		}
		return table.Flush()
	case "add":
		parsed, ok := auth.ParseRole(*role)
		if name == "" || !ok {
			return fmt.Errorf("polo users add <name> [--role admin|builder|viewer]")
		}
		if err := auth.CheckNameRules(name); err != nil {
			return err
		}
		if _, exists := users.ByName(name); exists {
			return storage.ErrNameTaken
		}
		password, err := newPassword(io)
		if err != nil {
			return err
		}
		user, err := users.Create(name, password, parsed)
		if err != nil {
			return err
		}
		fmt.Fprintf(io.Out, "%s added (%s): Polo sees it within 10 seconds\n", user.Name, user.Role)
		return nil
	case "reset-password":
		if name == "" {
			return fmt.Errorf("polo users reset-password <name>")
		}
		user, ok := users.ByName(name)
		if !ok {
			return fmt.Errorf("no user named %s in %s", name, *folder)
		}
		password, err := newPassword(io)
		if err != nil {
			return err
		}
		if _, err := users.SetPassword(user.ID, password); err != nil {
			return err
		}
		fmt.Fprintf(io.Out, "%s has a new password, and is signed out everywhere\n", user.Name)
		return nil
	}
	fmt.Fprint(io.Err, usage)
	return errUsage
}

// newPassword asks for a password twice on a terminal (without showing it), else reads the
// first line of the input; it checks the rules
func newPassword(io IO) (string, error) {
	var password string
	if file, ok := io.In.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		read := func(prompt string) (string, error) {
			fmt.Fprint(io.Err, prompt)
			value, err := term.ReadPassword(int(file.Fd()))
			fmt.Fprintln(io.Err)
			return string(value), err
		}
		first, err := read("Password: ")
		if err != nil {
			return "", err
		}
		again, err := read("Again: ")
		if err != nil {
			return "", err
		}
		if first != again {
			return "", errors.New("the two passwords differ")
		}
		password = first
	} else {
		line, err := bufio.NewReader(io.In).ReadString('\n')
		if err != nil && line == "" {
			return "", errors.New("no password in the input")
		}
		password = strings.TrimRight(line, "\r\n")
	}
	return password, auth.CheckPasswordRules(password)
}
