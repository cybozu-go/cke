package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cybozu-go/etcdutil"
	"github.com/cybozu-go/log"
	"github.com/spf13/pflag"
	"sigs.k8s.io/yaml"

	"github.com/cybozu-go/cke"
	"github.com/cybozu-go/cke/internal/localproxy"
)

var (
	flgConfigPath = pflag.String("config", "/etc/cke/config.yml", "configuration file path")
	flgInterval   = pflag.Duration("interval", 1*time.Minute, "check interval")
	flgLogLevel   = pflag.String("loglevel", "info", "Log level [critical,error,warning,info,debug]")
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

	cfg, err := loadConfig(*flgConfigPath)
	if err != nil {
		log.ErrorExit(err)
	}

	etcd, err := etcdutil.NewClient(cfg)
	if err != nil {
		log.ErrorExit(err)
	}
	defer etcd.Close()

	// Controller
	controller := localproxy.LocalProxy{Interval: *flgInterval, Storage: cke.Storage{Client: etcd}}
	err = controller.Run(ctx)
	// Errors after SIGINT or SIGTERM are caused by the cancellation, so exit normally.
	if err != nil && ctx.Err() == nil {
		log.ErrorExit(err)
	}
}
