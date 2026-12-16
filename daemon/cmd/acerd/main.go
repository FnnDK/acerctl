// acerd is the acerctl daemon: it owns io.github.fnndk.Acerd1 on the
// system bus and drives the kernel interfaces described in docs/api-dbus.md.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"acerctl/daemon/internal/hw"
	"acerctl/daemon/internal/scenarios"
	"acerctl/daemon/internal/service"
	"acerctl/daemon/internal/state"
)

// Version is set by the build (-ldflags "-X main.Version=...").
var Version = "0.1.0-dev"

func main() {
	var (
		useSessionBus       = flag.Bool("session", false, "use the session bus instead of the system bus (development)")
		shouldSkipPolkit    = flag.Bool("no-polkit", false, "skip polkit authorization (development)")
		isDryRun            = flag.Bool("dry-run", false, "log sysfs writes instead of performing them")
		shouldSimulateSetup = flag.Bool("simulate-setup", false, "with --simulate: pretend the system setup (acer_wmi option, Secure Boot key) is still to do")
		simulate            = flag.String("simulate", "", "simulate a model instead of probing the hardware: ANV15-52, the Aspire AG15-71P (battery control only), or the Predators PHN16-72 (4-zone keyboard, logo), PH16-71 (USB keyboard, light bar) and PH16-72 (USB keyboard, light bar, logo)")
		root                = flag.String("root", "", "testing: read and write the kernel interfaces under this directory, a fixture tree such as daemon/internal/hw/testdata/models/*/root, instead of /")
		statePath           = flag.String("state", state.DefaultPath, "state file")
		senseKey            = flag.String("sense-key", "cycle", "default action of the Sense key until one is chosen over D-Bus: cycle (thermal profile) or app (the session agent opens the app; 'none' is an alias)")
		isDebug             = flag.Bool("debug", false, "debug logging")
		shouldWatchTurboKey = flag.Bool("watch-turbo-key", false, "print each Acer WMI event and what the thermal profile did with it, to tell how the Turbo key arrives (needs no root), then exit on Ctrl-C")
		showVersion         = flag.Bool("version", false, "print the version and exit")
	)
	flag.Parse()
	if *showVersion {
		fmt.Println(Version)
		return
	}
	if *shouldWatchTurboKey {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		if err := hw.WatchTurboKey(ctx, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "acerd:", err)
			os.Exit(1)
		}
		return
	}
	level := slog.LevelInfo
	if *isDebug {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
	hw.DryRun = *isDryRun
	if *root != "" {
		abs, err := filepath.Abs(*root)
		if err != nil {
			slog.Error("root", "err", err)
			os.Exit(2)
		}
		hw.Root = abs
		slog.Info("kernel interfaces under a fixture tree", "root", abs)
	}

	config := service.Config{Session: *useSessionBus, NoPolkit: *shouldSkipPolkit || *useSessionBus, Version: Version, SenseKey: *senseKey,
		UpdateDir: filepath.Join(filepath.Dir(*statePath), "update")}
	var hardware *hw.Hardware
	if *simulate != "" {
		var err error
		if hardware, err = hw.Simulate(*simulate); err != nil {
			slog.Error("simulate", "err", err)
			os.Exit(2)
		}
		if *shouldSimulateSetup {
			hardware.Setup = hw.SimSetup()
		}
		slog.Info("simulating", "model", *simulate)
	} else {
		hardware = hw.Probe()
		config.Reprobe = hw.Probe
	}

	stateStore := state.Load(*statePath)
	scenarioStore := scenarios.Load(filepath.Join(filepath.Dir(*statePath), "scenarios.json"))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := service.New(config, hardware, stateStore, scenarioStore).Run(ctx); err != nil {
		slog.Error("acerd", "err", err)
		os.Exit(1)
	}
}
