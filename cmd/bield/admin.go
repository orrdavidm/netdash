package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/term"

	"github.com/manasseh-fikadu/bield/internal/store"
)

const adminUsage = `Usage:
  bield admin list [--data-dir directory]                List the admins and viewers
  bield admin add [--data-dir directory] <login>         Make a Tailscale login an admin
  bield admin add-viewer [--data-dir directory] <login>  Make a Tailscale login a viewer
  bield admin remove [--data-dir directory] <login>      Take a login's role away
  bield admin who-can-view [--data-dir directory] [tailnet|listed]
                                                         Show or set who can view Bield
  bield admin set-password [--data-dir directory] <login>
                                                         Set the password a login signs in with on
                                                         the home network, from the terminal or the
                                                         first line of standard input
  bield admin remove-password [--data-dir directory] <login>
                                                         Take a login's password away

Admins can do everything. Viewers see the dashboard, but can't change
anything or see logs, files or secrets. With who-can-view set to listed,
the default, only the admins and viewers can view Bield. With tailnet,
anyone who signs in from the tailnet is a viewer too.

Bield makes its first admins itself. Use "bield admin add" when no one can
sign in as an admin, such as when Bield's node is tagged. Changes apply at
once, even while Bield is running.
`

// adminArgs is how many arguments each admin command takes, at least and at most.
var adminArgs = map[string][2]int{
	"list":         {0, 0},
	"add":          {1, 1},
	"add-viewer":   {1, 1},
	"remove":       {1, 1},
	"who-can-view": {0, 1},

	"set-password":    {1, 1},
	"remove-password": {1, 1},
}

// admin runs "bield admin", which changes the database directly, so it's the
// way back in when no admin can sign in.
func admin(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) (err error) {
	if len(args) == 0 {
		fmt.Fprint(stderr, adminUsage)
		return errUsage
	}
	cmd := args[0]
	nargs, ok := adminArgs[cmd]
	if !ok {
		fmt.Fprint(stderr, adminUsage)
		return errUsage
	}
	fs := flag.NewFlagSet("bield admin "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := envDataDir()
	fs.StringVar(&dataDir, "data-dir", dataDir, "`directory` that holds Bield's database (env BIELD_DATA_DIR)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() < nargs[0] || fs.NArg() > nargs[1] {
		fmt.Fprint(stderr, adminUsage)
		return errUsage
	}
	if dataDir == "" {
		return errors.New("no data directory: set --data-dir or BIELD_DATA_DIR")
	}

	dbPath := filepath.Join(dataDir, "bield.db")
	// This command doesn't know how long an admin chose to keep history.
	st, err := store.Open(ctx, dbPath, store.Options{NoPrune: true})
	if err != nil {
		return fmt.Errorf("open %s: %w", dbPath, err)
	}
	defer func() { err = errors.Join(err, st.Close()) }()

	switch cmd {
	case "list":
		return listUsers(ctx, st, stdout, stderr)
	case "add":
		return setRole(ctx, st, fs.Arg(0), store.Admin, stdout)
	case "add-viewer":
		return setRole(ctx, st, fs.Arg(0), store.Viewer, stdout)
	case "remove":
		login, err := store.CleanLogin(fs.Arg(0))
		if err != nil {
			return err
		}
		removed, err := st.RemoveUser(ctx, login)
		if err != nil {
			return err
		}
		if removed {
			fmt.Fprintf(stdout, "%s no longer has a role\n", login)
			logAccess(ctx, st, "Took "+login+"'s role away", stdout)
		} else {
			fmt.Fprintf(stdout, "%s had no role\n", login)
		}
		return nil
	case "set-password":
		return setPassword(ctx, st, fs.Arg(0), stdin, stdout, stderr)
	case "remove-password":
		removed, err := st.RemovePassword(ctx, fs.Arg(0))
		if err != nil {
			return err
		}
		if !removed {
			fmt.Fprintf(stdout, "%s had no password\n", fs.Arg(0))
			return nil
		}
		fmt.Fprintf(stdout, "%s has no password now, and is signed out everywhere\n", fs.Arg(0))
		logAccess(ctx, st, "Removed "+fs.Arg(0)+"'s password", stdout)
		return nil
	default: // who-can-view
		return whoCanView(ctx, st, fs.Arg(0), stdout)
	}
}

func listUsers(ctx context.Context, st *store.Store, stdout, stderr io.Writer) error {
	who, users, err := st.Access(ctx)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	for _, u := range users {
		fmt.Fprintf(tw, "%s\t%s\n", u.Login, u.Role)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if len(users) == 0 {
		fmt.Fprintln(stderr, "Bield has no admins or viewers yet")
	}
	if who == store.Tailnet {
		fmt.Fprintln(stderr, "Anyone who signs in from the tailnet can view Bield too")
	} else {
		fmt.Fprintln(stderr, "No one else can view Bield")
	}
	return nil
}

func setRole(ctx context.Context, st *store.Store, login string, role store.Role, stdout io.Writer) error {
	login, err := store.CleanLogin(login)
	if err != nil {
		return err
	}
	changed, err := st.SetRole(ctx, login, role)
	if err != nil {
		return err
	}
	name := "a viewer"
	if role == store.Admin {
		name = "an admin"
	}
	if changed {
		fmt.Fprintf(stdout, "%s is now %s\n", login, name)
		logAccess(ctx, st, "Made "+login+" "+name, stdout)
	} else {
		fmt.Fprintf(stdout, "%s was already %s\n", login, name)
	}
	return nil
}

// setPassword sets login's password for the home network.
func setPassword(ctx context.Context, st *store.Store, login string, stdin io.Reader, stdout, stderr io.Writer) error {
	// Before asking for a password that can't be set.
	role, err := st.OwnRole(ctx, login)
	if err != nil {
		return err
	}
	if role == "" {
		return fmt.Errorf("%s: %w", login, store.ErrNoRole)
	}
	password, err := readPassword(login, stdin, stderr)
	if err != nil {
		return err
	}
	if err := st.SetPassword(ctx, login, password); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Set the password of %s, and signed them out everywhere\n", login)
	logAccess(ctx, st, "Set "+login+"'s password", stdout)
	return nil
}

// readPassword asks for a password twice if stdin is a terminal, without
// showing it, and otherwise reads the first line.
func readPassword(login string, stdin io.Reader, stderr io.Writer) (string, error) {
	f, ok := stdin.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		line, err := bufio.NewReader(io.LimitReader(stdin, store.MaxPasswordBytes+2)).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", fmt.Errorf("read the password: %w", err)
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	ask := func(prompt string) (string, error) {
		fmt.Fprint(stderr, prompt)
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(stderr)
		return string(b), err
	}
	password, err := ask(fmt.Sprintf("New password for %s (at least %d characters): ", login, store.MinPasswordRunes))
	if err != nil {
		return "", err
	}
	again, err := ask("The same again: ")
	if err != nil {
		return "", err
	}
	if password != again {
		return "", errors.New("the two passwords differ, so nothing changed")
	}
	return password, nil
}

// whoCanView prints who can view Bield, or sets it to who.
func whoCanView(ctx context.Context, st *store.Store, who string, stdout io.Writer) error {
	if who == "" {
		who, err := st.WhoCanView(ctx)
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, who)
		return nil
	}
	changed, err := st.SetWhoCanView(ctx, who)
	if err != nil {
		return err
	}
	msg := "Let only the users with a role view Bield"
	if who == store.Tailnet {
		fmt.Fprintln(stdout, "Anyone who signs in from the tailnet can view Bield")
		msg = "Let anyone on the tailnet view Bield"
	} else {
		fmt.Fprintln(stdout, "Only Bield's admins and viewers can view it")
	}
	if changed {
		logAccess(ctx, st, msg, stdout)
	}
	return nil
}

// logAccess adds a change to who has a role to the activity log, as the
// API does for one an admin makes. It only warns if it can't, since the
// change is made.
func logAccess(ctx context.Context, st *store.Store, msg string, stdout io.Writer) {
	err := st.AddEvents(ctx, store.Event{At: time.Now(), Level: "info", Kind: "access", Message: msg + " with bield admin"})
	if err != nil {
		fmt.Fprintf(stdout, "Bield couldn't add this to its activity log: %v\n", err)
	}
}
