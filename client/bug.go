package main

// "zorven bug" (takma ad report-bug): Zorven ekibine hata bildirimi. Gonderim ve
// tani metni client/bugreport'tadir (masaustu uygulamasi da ayni kodu kullanir).

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"github.com/tkodcumpeg4/zorven/client/bugreport"
	"github.com/tkodcumpeg4/zorven/client/config"
	"github.com/tkodcumpeg4/zorven/client/i18n"
)

type bugOpts struct {
	title, description, email string
	diagnostics, yes          bool
	server, caCert            string
	insecure                  bool
}

func newBugCmd() *cobra.Command {
	var o bugOpts
	cmd := &cobra.Command{
		Use:          "bug",
		Aliases:      []string{"report-bug"},
		Short:        i18n.T("bug.cmd"),
		Long:         i18n.T("bug.long"),
		Example:      "  zorven bug\n  zorven report-bug --yes --title \"...\" --description \"...\" --diagnostics",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _ := config.Load()
			target := bugreport.Target{
				Server:     resolveServerAddr(o.server, cfg),
				Insecure:   o.insecure || cfg.Insecure,
				CACertPath: firstNonEmpty(o.caCert, cfg.CACertPath),
			}
			return runBug(cmd.Context(), o, target, cmd.InOrStdin(), cmd.OutOrStdout(), stdinIsTTY(), func() string {
				return cliDiagnostics(target.Server)
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.title, "title", "", i18n.T("bug.flag.title"))
	f.StringVar(&o.description, "description", "", i18n.T("bug.flag.desc"))
	f.StringVar(&o.email, "email", "", i18n.T("bug.flag.email"))
	f.BoolVar(&o.diagnostics, "diagnostics", false, i18n.T("bug.flag.diag"))
	f.BoolVarP(&o.yes, "yes", "y", false, i18n.T("bug.flag.yes"))
	f.StringVar(&o.server, "server", "", i18n.T("bug.flag.server"))
	f.BoolVar(&o.insecure, "insecure", false, i18n.T("bug.flag.insecure"))
	f.StringVar(&o.caCert, "ca-cert", "", i18n.T("main.flag.ca_cert"))
	return cmd
}

// cliDiagnostics, bu makinedeki ajan durumu ve (biliniyorsa) ajan gunlugu.
func cliDiagnostics(server string) string {
	state := "not running"
	ep, r, ferr := findAgent()
	switch {
	case ep != nil && r != nil:
		state = "running in the foreground"
		if ep.Service {
			state = "running as a service"
		}
		if r.Version != "" {
			state += " (version " + r.Version + ")"
		}
	case ferr != nil:
		state = "unknown (control channel not accessible)"
	}
	return bugreport.Diagnostics(bugreport.Info{
		App: "cli", Version: version, Agent: state, Server: server, LogPath: agentLogPath(),
	})
}

// runBug, eksik alanlari (terminalde ve --yes yoksa) sorar, tani metnini onayla
// ekler ve gonderir. Hata donerse cikis kodu sifirdan farklidir.
func runBug(ctx context.Context, o bugOpts, target bugreport.Target, in io.Reader, out io.Writer, tty bool, diag func() string) error {
	title := strings.TrimSpace(o.title)
	desc := strings.TrimSpace(o.description)
	email := strings.TrimSpace(o.email)
	interactive := tty && !o.yes
	if !interactive && (title == "" || desc == "") {
		return errors.New(i18n.T("bug.err.missing"))
	}
	// Bayrakla verilen gecersiz deger, soru sormadan once bildirilir.
	for _, f := range [][2]string{{"title", title}, {"description", desc}, {"email", email}} {
		if f[1] != "" {
			if err := bugreport.ValidateField(f[0], f[1]); err != nil {
				return err
			}
		}
	}

	br := bufio.NewReader(in)
	// line, tek satir okur; girdi biterse (Ctrl+D) ok=false.
	line := func() (string, bool) {
		s, err := br.ReadString('\n')
		return strings.TrimSpace(s), err == nil || s != ""
	}
	aborted := errors.New(i18n.T("bug.err.aborted"))
	// ask, gecerli bir deger girilene kadar sorar.
	ask := func(field string, read func() (string, bool)) (string, error) {
		for {
			v, ok := read()
			if !ok {
				return "", aborted
			}
			err := bugreport.ValidateField(field, v)
			if err == nil {
				return v, nil
			}
			fmt.Fprintln(out, err)
		}
	}

	if interactive {
		askedAny := title == "" || desc == ""
		var err error
		if title == "" {
			if title, err = ask("title", func() (string, bool) {
				fmt.Fprint(out, i18n.T("bug.prompt.title"))
				return line()
			}); err != nil {
				return err
			}
		}
		if desc == "" {
			if desc, err = ask("description", func() (string, bool) {
				fmt.Fprintln(out, i18n.T("bug.prompt.desc"))
				var lines []string
				for {
					s, rerr := br.ReadString('\n')
					s = strings.TrimRight(s, " \t\r\n")
					if s != "" {
						lines = append(lines, s)
					}
					if rerr != nil { // Ctrl+D: yazilan varsa kullan
						return strings.TrimSpace(strings.Join(lines, "\n")), len(lines) > 0
					}
					if s == "" {
						return strings.TrimSpace(strings.Join(lines, "\n")), true
					}
				}
			}); err != nil {
				return err
			}
		}
		if email == "" && askedAny {
			if email, err = ask("email", func() (string, bool) {
				fmt.Fprint(out, i18n.T("bug.prompt.email"))
				return line()
			}); err != nil {
				return err
			}
		}
	}

	rep := bugreport.Report{
		Title: title, Description: desc, Email: email,
		Source: "cli", Version: version, Page: "zorven bug",
	}
	switch {
	case o.diagnostics:
		rep.Diagnostics = diag()
	case interactive:
		d := diag()
		fmt.Fprintf(out, "\n%s\n\n%s\n", i18n.T("bug.diag.header"), d)
		fmt.Fprint(out, i18n.T("bug.prompt.attach"))
		ans, _ := line()
		switch strings.ToLower(ans) {
		case "y", "yes", "e", "evet":
			rep.Diagnostics = d
		}
	}

	if ctx == nil {
		ctx = context.Background()
	}
	id, err := bugreport.Send(ctx, target, rep)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.T("bug.sent", id))
	return nil
}

// firstNonEmpty, kirpildiktan sonra bos olmayan ilk degeri doner.
func firstNonEmpty(a, b string) string {
	if a = strings.TrimSpace(a); a != "" {
		return a
	}
	return strings.TrimSpace(b)
}
