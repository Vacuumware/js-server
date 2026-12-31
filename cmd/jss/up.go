package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/Vacuumware/js-server/internal/names"
	"github.com/Vacuumware/js-server/internal/public"
	"github.com/Vacuumware/js-server/internal/status"
	"github.com/Vacuumware/js-server/internal/store"
)

const upUsage = `Usage:
  jss up --modules-dir <dir> [flags]

Runs the server: a public listener and a loopback-only, read-only status listener.

Flags:
  --public-addr <addr>        public listener address (default 127.0.0.1:8080)
  --status-addr <addr>        status listener; a literal loopback IP with a port (default 127.0.0.1:8081)
  --status-hosts <list>       comma-separated Host values the status listener accepts
                              (default 127.0.0.1:<port>,localhost:<port>,[::1]:<port>)
  --db <path>                 SQLite database (default ./js-server.db)
  --modules-dir <dir>         folder of module .js files (required)
  --trusted-proxies <cidrs>   comma-separated CIDRs of direct peers allowed to set the client-IP header
  --client-ip-header <name>   CF-Connecting-IP or X-Forwarded-For (default CF-Connecting-IP)
  --public-url <url>          https URL of the public listener, used only to render embed tags

Warning: a trusted local reverse proxy must only accept traffic from the CDN,
or overwrite the client-IP header; otherwise visitors choose their own IP.
`

const shutdownTimeout = 10 * time.Second

type upConfig struct {
	publicAddr     string
	statusAddr     netip.AddrPort
	statusHosts    []string // nil means derived from the bound status port
	db             string
	modulesDir     string
	trustedProxies []netip.Prefix
	clientIPHeader string
	publicURL      string
}

func (a *app) parseUp(args []string) (upConfig, error) {
	pos, values, help, err := a.parseArgs(args, upUsage, map[string]bool{
		"public-addr": false, "status-addr": false, "status-hosts": false, "db": false,
		"modules-dir": false, "trusted-proxies": false, "client-ip-header": false, "public-url": false,
	})
	if err != nil {
		return upConfig{}, err
	}
	bad := func(msg string) (upConfig, error) {
		return upConfig{}, &usageError{msg: "up: " + msg, usage: upUsage}
	}
	if len(pos) != 0 {
		return bad("takes no arguments")
	}
	var cfg upConfig
	var ok, set bool
	if cfg.publicAddr, _ = values.get("public-addr", "127.0.0.1:8080"); !names.PublicAddr(cfg.publicAddr) {
		return bad("--public-addr must be <host>:<port> with host an IPv4, a bracketed IPv6, or localhost")
	}
	statusAddr, _ := values.get("status-addr", "127.0.0.1:8081")
	if cfg.statusAddr, ok = names.StatusAddr(statusAddr); !ok {
		return bad("--status-addr must be a literal loopback IP (127.0.0.0/8, [::1], or IPv4-mapped 127.0.0.0/8) with a port")
	}
	if hosts, set := values.get("status-hosts", ""); set {
		if cfg.statusHosts, ok = names.HostList(hosts); !ok {
			return bad("--status-hosts must be comma-separated <host>[:<port>] entries")
		}
	}
	if cfg.db, _ = values.get("db", defaultDB); !names.Path(cfg.db) {
		return bad("--db " + pathRule)
	}
	if cfg.modulesDir, set = values.get("modules-dir", ""); set && !names.Path(cfg.modulesDir) {
		return bad("--modules-dir " + pathRule)
	}
	if proxies, set := values.get("trusted-proxies", ""); set {
		if cfg.trustedProxies, ok = names.CIDRList(proxies); !ok {
			return bad("--trusted-proxies must be comma-separated CIDRs with no host bits set")
		}
	}
	cfg.clientIPHeader, _ = values.get("client-ip-header", "CF-Connecting-IP")
	if cfg.clientIPHeader != "CF-Connecting-IP" && cfg.clientIPHeader != "X-Forwarded-For" {
		return bad("--client-ip-header must be CF-Connecting-IP or X-Forwarded-For")
	}
	if cfg.publicURL, set = values.get("public-url", ""); set && !names.PublicURL(cfg.publicURL) {
		return bad("--public-url must be https://<host>[:<port>] with no path, query, or fragment")
	}
	if help {
		return upConfig{}, a.showHelp(upUsage)
	}
	if _, set := values["modules-dir"]; !set {
		return bad("--modules-dir is required")
	}
	return cfg, nil
}

func (a *app) up(ctx context.Context, args []string) int {
	cfg, err := a.parseUp(args)
	if err != nil {
		return a.fail(err)
	}
	log := slog.New(slog.NewTextHandler(a.stderr, nil))
	if err := a.serve(ctx, cfg, log); err != nil {
		log.Error("startup failed", "err", err)
		return exitRuntime
	}
	return exitOK
}

// serve runs the startup sequence after flag validation, then serves until
// ctx is cancelled and shuts both listeners down.
func (a *app) serve(ctx context.Context, cfg upConfig, log *slog.Logger) error {
	st, err := store.OpenOrCreate(ctx, cfg.db)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer st.Close()

	if err := checkDir(cfg.modulesDir); err != nil {
		return fmt.Errorf("--modules-dir: %w", err)
	}

	publicLn, err := net.Listen("tcp", cfg.publicAddr)
	if err != nil {
		return fmt.Errorf("bind public listener: %w", err)
	}
	defer publicLn.Close()
	statusLn, err := net.Listen("tcp", cfg.statusAddr.String())
	if err != nil {
		return fmt.Errorf("bind status listener: %w", err)
	}
	defer statusLn.Close()

	hosts := cfg.statusHosts
	if hosts == nil {
		hosts = status.DefaultHosts(uint16(statusLn.Addr().(*net.TCPAddr).Port))
	}
	logConfig(log, cfg, publicLn.Addr().String(), statusLn.Addr().String(), hosts)

	publicSrv := public.NewServer(public.NewHandler(st, log), log)
	statusSrv := status.NewServer(status.NewHandler(hosts, log), log)

	errc := make(chan error, 2)
	go func() { errc <- publicSrv.Serve(publicLn) }()
	go func() { errc <- statusSrv.Serve(statusLn) }()
	if a.ready != nil {
		a.ready(publicLn.Addr().String(), statusLn.Addr().String())
	}

	var serveErr error
	select {
	case <-ctx.Done():
		log.Info("shutting down")
	case serveErr = <-errc:
		log.Error("listener failed", "err", serveErr)
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := errors.Join(publicSrv.Shutdown(shutdownCtx), statusSrv.Shutdown(shutdownCtx)); err != nil {
		log.Error("shutdown", "err", err)
	}
	return serveErr
}

func logConfig(log *slog.Logger, cfg upConfig, publicAddr, statusAddr string, hosts []string) {
	proxies := make([]string, len(cfg.trustedProxies))
	for i, p := range cfg.trustedProxies {
		proxies[i] = p.String()
	}
	log.Info("starting",
		"public_addr", publicAddr,
		"status_addr", statusAddr,
		"status_hosts", strings.Join(hosts, ","),
		"db", cfg.db,
		"modules_dir", cfg.modulesDir,
		"trusted_proxies", strings.Join(proxies, ","),
		"client_ip_header", cfg.clientIPHeader,
		"public_url", cfg.publicURL,
	)
	if len(cfg.trustedProxies) == 0 && isLoopbackAddr(cfg.publicAddr) {
		log.Warn("--trusted-proxies is empty and --public-addr is loopback: if a reverse proxy forwards to it, every visitor shares the proxy's address for rate limits")
	}
}

// checkDir requires a directory whose entries can be listed; os.Stat alone
// succeeds on a directory without read permission.
func checkDir(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return errors.New("not found or not readable")
	}
	if !fi.IsDir() {
		return errors.New("not a directory")
	}
	d, err := os.Open(path)
	if err != nil {
		return errors.New("not readable")
	}
	defer d.Close()
	if _, err := d.ReadDir(1); err != nil && !errors.Is(err, io.EOF) {
		return errors.New("not readable")
	}
	return nil
}

func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}
