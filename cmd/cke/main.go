package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cybozu-go/etcdutil"
	"github.com/cybozu-go/log"
	"github.com/spf13/pflag"
	"go.etcd.io/etcd/client/v3/concurrency"
	"golang.org/x/sync/errgroup"
	"sigs.k8s.io/yaml"

	"github.com/cybozu-go/cke"
	"github.com/cybozu-go/cke/internal/sabakan"
	"github.com/cybozu-go/cke/internal/server"
)

var (
	flgHTTP                 = pflag.String("http", "0.0.0.0:10180", "<Listen IP>:<Port number>")
	flgConfigPath           = pflag.String("config", "/etc/cke/config.yml", "configuration file path")
	flgInterval             = pflag.String("interval", "1m", "check interval")
	flgSessionTTL           = pflag.String("session-ttl", "60s", "leader session's TTL")
	flgDebugSabakan         = pflag.Bool("debug-sabakan", false, "debug sabakan integration")
	flgMaxConcurrentUpdates = pflag.Int("max-concurrent-updates", 10, "the maximum number of components that can be updated simultaneously")
	flgLogLevel             = pflag.String("loglevel", "info", "Log level [critical,error,warning,info,debug]")
)

func loadConfig(p string) (*etcdutil.Config, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	cfg := cke.NewEtcdConfig()
	err = yaml.Unmarshal(b, cfg)
	if err != nil {
		return nil, err
	}

	return cfg, nil
}

func main() {
	pflag.Parse()
	if err := log.DefaultLogger().SetThresholdByName(*flgLogLevel); err != nil {
		log.ErrorExit(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	interval, err := time.ParseDuration(*flgInterval)
	if err != nil {
		log.ErrorExit(err)
	}

	ttl, err := time.ParseDuration(*flgSessionTTL)
	if err != nil {
		log.ErrorExit(err)
	}

	cfg, err := loadConfig(*flgConfigPath)
	if err != nil {
		log.ErrorExit(err)
	}

	etcd, err := etcdutil.NewClient(cfg)
	if err != nil {
		log.ErrorExit(err)
	}
	defer etcd.Close()

	addon := sabakan.NewIntegrator(etcd)
	if *flgDebugSabakan {
		err := server.RunIntegrator(context.WithValue(ctx, sabakan.WaitSecs, float64(5)), addon)
		if err != nil && ctx.Err() == nil {
			log.ErrorExit(err)
		}
		return
	}

	session, err := concurrency.NewSession(etcd, concurrency.WithTTL(int(ttl.Seconds())))
	if err != nil {
		log.ErrorExit(err)
	}
	defer func() {
		// Checking the session to avoid an error caused by duplicated closing.
		select {
		case <-session.Done():
			return
		default:
			session.Close()
		}
	}()

	maxConcurrentUpdates := *flgMaxConcurrentUpdates
	if maxConcurrentUpdates <= 0 {
		log.ErrorExit(errors.New("max-concurrent-updates must be greater than 0"))
	}

	// Controller
	controller := server.NewController(session, addon, &server.Config{
		Interval:             interval,
		MaxConcurrentUpdates: maxConcurrentUpdates,
	})
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		return controller.Run(gctx)
	})

	// API server
	g.Go(func() error {
		return runHTTPServer(gctx, *flgHTTP, etcd)
	})
	err = g.Wait()
	// Exit normally if SIGINT or SIGTERM, not an error, stopped the group first.
	// Errors after the signal are caused by the cancellation.
	if err != nil && context.Cause(gctx) != context.Cause(ctx) {
		log.ErrorExit(err)
	}
}
