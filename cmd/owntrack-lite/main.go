package main

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	owntracklite "owntrack-lite"
	"owntrack-lite/internal/api"
	"owntrack-lite/internal/config"
	"owntrack-lite/internal/db"
	"owntrack-lite/internal/proof"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "healthcheck":
			runHealthcheck()
			return
		case "hash-password":
			runHashPassword(os.Args[2:])
			return
		}
	}
	runServe()
}

func runHashPassword(args []string) {
	colon := false
	algo := "argon2id"
	var posArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--colon":
			colon = true
		case a == "--algo" && i+1 < len(args):
			i++
			algo = strings.ToLower(strings.TrimSpace(args[i]))
		case strings.HasPrefix(a, "--algo="):
			algo = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(a, "--algo=")))
		default:
			posArgs = append(posArgs, a)
		}
	}

	var pw string
	if len(posArgs) > 0 {
		pw = posArgs[0]
	} else {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			fmt.Fprintln(os.Stderr, "usage: owntrack-lite hash-password [--algo argon2id|pbkdf2] [--colon] [password] (or pipe password via stdin)")
			os.Exit(1)
		}
		pw = strings.TrimRight(line, "\r\n")
	}
	if pw == "" {
		fmt.Fprintln(os.Stderr, "error: password must not be empty")
		fmt.Fprintln(os.Stderr, "usage: owntrack-lite hash-password [--algo argon2id|pbkdf2] [--colon] [password] (or pipe password via stdin)")
		os.Exit(1)
	}

	var h string
	var err error
	switch algo {
	case "argon2id", "":
		h, err = api.HashAuthPassword(pw)
	case "pbkdf2":
		h, err = api.HashAuthPasswordPBKDF2(pw)
	default:
		fmt.Fprintf(os.Stderr, "error: unsupported --algo %q (expected argon2id or pbkdf2)\n", algo)
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	if colon {
		h = strings.TrimPrefix(strings.ReplaceAll(h, "$", ":"), ":")
	}
	fmt.Println(h)
	if !colon {
		fmt.Fprintln(os.Stderr, "Tip: wrap in single quotes in .env (e.g. AUTH_PASS='$argon2id$v=19$...'), or pass --colon to avoid '$' expansion.")
	}
}

func runHealthcheck() {
	cfg := config.Load()
	addr := cfg.ListenAddr
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + addr + "/api/health")
	if err != nil || resp.StatusCode != http.StatusOK {
		os.Exit(1)
	}
	os.Exit(0)
}

func runServe() {
	cfg := config.Load()

	store, err := db.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer store.Close()

	srv := &api.Server{
		Cfg:      cfg,
		Store:    store,
		StaticFS: owntracklite.WebFS(),
	}

	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	bgCtx, bgCancel := context.WithCancel(context.Background())
	defer bgCancel()
	if !cfg.DisableAutoTSA {
		proof.StartAutoSealer(bgCtx, store, cfg.TimeZone, cfg.TSAURL, cfg.AutoTSATime)
	}

	authPassMode := "none"
	if cfg.BasicAuthPass != "" {
		if scheme := api.AuthPasswordScheme(cfg.BasicAuthPass); scheme != "" {
			authPassMode = scheme
			if err := api.ValidateAuthPasswordHash(cfg.BasicAuthPass); err != nil {
				log.Printf("[auth] WARNING: AUTH_PASS looks like a malformed/truncated password hash (%v) — wrap in single quotes in .env (AUTH_PASS='$argon2id$...') or use --colon", err)
			}
		} else {
			authPassMode = "plain"
		}
	}

	go func() {
		st, _ := store.GetStats(context.Background())
		var totalPts int64
		if st != nil {
			totalPts = st.TotalPoints
		}
		log.Printf("[server] owntrack-lite listening on %s | db=%s (%d pts) | tz=%s | ui_auth=%v | auth_pass=%s | trust_proxy=%v | auto_tsa=%v | auto_tsa_time=%s | log_ingest=%s | photon=%v",
			cfg.ListenAddr,
			cfg.DBPath,
			totalPts,
			cfg.TimeZone,
			cfg.BasicAuthUser != "" && cfg.BasicAuthPass != "",
			authPassMode,
			cfg.TrustProxyAuth,
			!cfg.DisableAutoTSA,
			cfg.AutoTSATime,
			cfg.LogIngest,
			cfg.PhotonURL != "",
		)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http serve: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	bgCancel()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(ctx)
	log.Println("owntrack-lite stopped cleanly")
}
