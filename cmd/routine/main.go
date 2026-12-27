// Command routine runs the Routine server: a dead simple, smartwatch-centered
// routine planner. Run "routine help" for the commands.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // time zones work in a scratch container too

	"golang.org/x/term"

	"github.com/tborwi/routine/internal/auth"
	"github.com/tborwi/routine/internal/config"
	"github.com/tborwi/routine/internal/notify"
	"github.com/tborwi/routine/internal/sched"
	"github.com/tborwi/routine/internal/server"
	"github.com/tborwi/routine/internal/store"
	"github.com/tborwi/routine/web"
)

// version is set at build time: -ldflags "-X main.version=1.2.3".
var version = "dev"

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "healthcheck":
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		err = server.HealthCheck(ctx, envOr("ROUTINE_ADDR", ":8080"))
	case "user":
		err = userCmd(os.Args[2:])
	case "providers":
		fmt.Println("Identity providers (set the variables to turn one on; callback URL: <ROUTINE_BASE_URL>/auth/<id>/callback):")
		for _, l := range auth.EnvHelp() {
			fmt.Println("  " + l)
		}
		fmt.Println("  oidc       ROUTINE_OIDC_ISSUER ROUTINE_OIDC_CLIENT_ID ROUTINE_OIDC_CLIENT_SECRET [ROUTINE_OIDC_LABEL] [ROUTINE_OIDC_SCOPES]")
		fmt.Println("  (more OIDC servers: ROUTINE_OIDC_PROVIDERS=name1,name2 and ROUTINE_OIDC_<NAME>_ISSUER etc.)")
	case "version", "--version", "-v":
		fmt.Println("routine", version)
	case "help", "--help", "-h":
		fmt.Print(`Routine ` + version + `

  routine                      run the server (same as "routine serve")
  routine healthcheck          exit 0 when the server on ROUTINE_ADDR answers
  routine user list            list accounts
  routine user add <name>      create a username/password account (password from stdin)
  routine user passwd <name>   set a password (from stdin)
  routine user delete <name>   delete an account and all its data
  routine providers            list sign-in providers and their settings
  routine version

Settings are environment variables; see README.md.
`)
	default:
		err = fmt.Errorf("unknown command %q (try: routine help)", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "routine:", err)
		os.Exit(1)
	}
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func openStore(cfg *config.Config) (*store.Store, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, err
	}
	return store.Open(filepath.Join(cfg.DataDir, "routine.db"))
}

// vapidKeys loads the server's Web Push keys, creating them on first start.
func vapidKeys(ctx context.Context, st *store.Store) (priv, pub string, err error) {
	priv, err = st.GetKV(ctx, "vapid_private")
	if err != nil {
		return "", "", err
	}
	pub, err = st.GetKV(ctx, "vapid_public")
	if err != nil || (priv != "" && pub != "") {
		return priv, pub, err
	}
	if priv, pub, err = notify.GenerateVAPID(); err != nil {
		return "", "", err
	}
	if err = st.SetKV(ctx, "vapid_private", priv); err != nil {
		return "", "", err
	}
	return priv, pub, st.SetKV(ctx, "vapid_public", pub)
}

func serve() error {
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	priv, pub, err := vapidKeys(ctx, st)
	if err != nil {
		return fmt.Errorf("web push keys: %w", err)
	}
	// Identity provider libraries use the default client: give it a timeout.
	http.DefaultClient.Timeout = 20 * time.Second

	reg, warnings := auth.NewRegistry(cfg.BaseURL.String(), os.Getenv)
	for _, w := range warnings {
		log.Warn(w)
	}
	client := notify.NewHTTPClient(cfg.PublicOnly)
	disp := &notify.Dispatcher{Store: st, Client: client, BaseURL: cfg.BaseURL.String(), Version: version, Log: log,
		Push: &notify.WebPush{Public: pub, Private: priv, Subject: cfg.VAPIDSubject, Client: client}}
	srv, err := server.New(server.Options{Config: cfg, Store: st, Auth: reg, Deliver: disp, VAPIDPublic: pub,
		Version: version, Log: log, Static: web.FS})
	if err != nil {
		return err
	}
	sch := &sched.Scheduler{Store: st, Deliver: disp, Log: log}
	schedDone := make(chan struct{})
	go func() { sch.Run(ctx); close(schedDone) }()

	hs := &http.Server{Addr: cfg.Addr, Handler: srv, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	names := []string{}
	for _, p := range reg.List() {
		names = append(names, p.ID)
	}
	if cfg.LocalLogin {
		names = append([]string{"password"}, names...)
	}
	log.Info("Routine is running", "version", version, "addr", cfg.Addr, "url", cfg.BaseURL.String(),
		"sign_in", strings.Join(names, ","), "signup", cfg.Signup)
	if !cfg.Secure() && cfg.BaseURL.Hostname() != "localhost" && cfg.BaseURL.Hostname() != "127.0.0.1" {
		log.Warn("ROUTINE_BASE_URL is not https: phones only allow notifications and app install over HTTPS (or localhost)")
	}

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	log.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = hs.Shutdown(sctx)
	stop()
	<-schedDone
	return nil
}

// ---------------------------------------------------------------- user admin

func readPassword(prompt string) (string, error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, prompt)
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", errors.New("no password on stdin")
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func userCmd(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: routine user list | add <name> | passwd <name> | delete <name>")
	}
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	need := func() (string, error) {
		if len(args) < 2 {
			return "", fmt.Errorf("usage: routine user %s <name>", args[0])
		}
		return args[1], nil
	}
	switch args[0] {
	case "list":
		users, err := st.ListUsers(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("%-5s %-20s %-24s %-28s %s\n", "ID", "USERNAME", "NAME", "EMAIL", "CREATED")
		for _, u := range users {
			fmt.Printf("%-5d %-20s %-24s %-28s %s\n", u.ID, u.Username, u.Name, u.Email,
				time.Unix(u.CreatedAt, 0).Format("2006-01-02"))
		}
		return nil
	case "add", "passwd":
		name, err := need()
		if err != nil {
			return err
		}
		if !auth.ValidUsername(name) {
			return errors.New("username: 3-40 letters, digits or . _ - @")
		}
		pw, err := readPassword("Password for " + name + ": ")
		if err != nil {
			return err
		}
		if !auth.ValidPassword(pw) {
			return errors.New("password: at least 8 characters")
		}
		hash, err := auth.HashPassword(pw)
		if err != nil {
			return err
		}
		if args[0] == "passwd" {
			u, err := st.UserByUsername(ctx, name)
			if err != nil {
				return fmt.Errorf("no user %q", name)
			}
			u.PasswordHash = hash
			if err := st.UpdateUser(ctx, u); err != nil {
				return err
			}
			fmt.Println("Password changed for", name)
			return st.DeleteUserSessions(ctx, u.ID, nil)
		}
		u := &store.User{Name: name, Username: name, PasswordHash: hash, Timezone: "UTC", TZAuto: true, Clock: "24",
			VibeIntensity: 70, VibeDuration: 600, ShowName: true, CreatedAt: time.Now().Unix()}
		if err := st.CreateUser(ctx, u); errors.Is(err, store.ErrConflict) {
			return fmt.Errorf("username %q is taken", name)
		} else if err != nil {
			return err
		}
		fmt.Println("Created", name)
		return nil
	case "delete":
		name, err := need()
		if err != nil {
			return err
		}
		u, err := st.UserByUsername(ctx, name)
		if err != nil {
			return fmt.Errorf("no user %q", name)
		}
		if err := st.DeleteUser(ctx, u.ID); err != nil {
			return err
		}
		fmt.Println("Deleted", name, "and all their data")
		return nil
	}
	return fmt.Errorf("unknown user command %q", args[0])
}
