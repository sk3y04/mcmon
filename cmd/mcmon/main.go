// Command mcmon is a system monitor: a Bubble Tea TUI plus a JSON dump mode.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sk3y04/mcmon/internal/aggregator"
	"github.com/sk3y04/mcmon/internal/aggregator/appmatch"
	"github.com/sk3y04/mcmon/internal/collectors"
	"github.com/sk3y04/mcmon/internal/collectors/cpu"
	"github.com/sk3y04/mcmon/internal/collectors/disk"
	"github.com/sk3y04/mcmon/internal/collectors/gpu"
	"github.com/sk3y04/mcmon/internal/collectors/gpu/amd"
	"github.com/sk3y04/mcmon/internal/collectors/gpu/drmfd"
	"github.com/sk3y04/mcmon/internal/collectors/gpu/intel"
	"github.com/sk3y04/mcmon/internal/collectors/gpu/nvidia"
	"github.com/sk3y04/mcmon/internal/collectors/memory"
	"github.com/sk3y04/mcmon/internal/collectors/network"
	"github.com/sk3y04/mcmon/internal/collectors/process"
	"github.com/sk3y04/mcmon/internal/collectors/service"
	"github.com/sk3y04/mcmon/internal/collectors/zfs"
	"github.com/sk3y04/mcmon/internal/models"
	"github.com/sk3y04/mcmon/internal/tui"
)

// version is injected at link time via -ldflags "-X main.version=...".
// When empty, resolvedVersion falls back to Go module build info and then to
// defaultVersion so `go install ...@v1.2.0` reports the tagged release version.
var version = ""

const defaultVersion = "1.2.0"

func resolvedVersion() string {
	return resolveVersion(version, func() string {
		info, ok := debug.ReadBuildInfo()
		if !ok {
			return ""
		}
		return info.Main.Version
	})
}

func resolveVersion(injected string, buildVersion func() string) string {
	if v := strings.TrimSpace(injected); v != "" {
		return v
	}
	if buildVersion != nil {
		if v := strings.TrimSpace(buildVersion()); v != "" && v != "(devel)" {
			return v
		}
	}
	return defaultVersion
}

// domainSet parses --only.
type domainSet map[string]bool

var allDomains = []string{"cpu", "memory", "disk", "network", "gpu", "processes", "apps", "services"}

func (d domainSet) has(name string) bool { return d[name] }

func parseOnly(s string) (domainSet, error) {
	out := domainSet{}
	if strings.TrimSpace(s) == "" {
		for _, n := range allDomains {
			out[n] = true
		}
		return out, nil
	}
	for part := range strings.SplitSeq(s, ",") {
		name := strings.TrimSpace(part)
		if name == "" {
			continue
		}
		switch name {
		case "cpu", "memory", "disk", "network", "gpu", "processes", "apps", "services":
			out[name] = true
			// apps are derived from processes: asking for apps implies both.
			if name == "apps" {
				out["processes"] = true
			}
		default:
			return nil, fmt.Errorf("unknown domain %q", name)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("--only selected no domain")
	}
	return out, nil
}

type options struct {
	dumpJSON         bool
	only             string
	interval         time.Duration
	intervalExplicit bool
	procRoot         string
	sysRoot          string
	cpuScale         string
	gpuEvery         int
	gpuIdle          int
	showVer          bool
}

func main() {
	var o options
	flag.BoolVar(&o.dumpJSON, "dump-json", false, "take two samples --interval apart, print the second as JSON and exit")
	flag.StringVar(&o.only, "only", "", "comma-separated domains: cpu,memory,disk,network,gpu,processes,apps,services")
	flag.DurationVar(&o.interval, "interval", time.Second, "sampling interval")
	flag.StringVar(&o.procRoot, "proc-root", "/proc", "proc filesystem root")
	flag.StringVar(&o.sysRoot, "sys-root", "/sys", "sys filesystem root")
	flag.StringVar(&o.cpuScale, "cpu-scale", "machine", "process CPU normalisation: machine|core")
	flag.IntVar(&o.gpuEvery, "gpu-proc-every", 1, "run the DRM fdinfo process sweep every N ticks")
	flag.IntVar(&o.gpuIdle, "gpu-rescan-idle", 3, "rescan PIDs without DRM fds every N sweeps")
	flag.BoolVar(&o.showVer, "version", false, "print version and exit")
	flag.Usage = func() {
		w := flag.CommandLine.Output()
		_, _ = fmt.Fprint(w, "mcmon - Linux terminal system monitor and JSON telemetry CLI\n\nUsage:\n  mcmon [flags]\n\nFlags:\n")
		flag.PrintDefaults()
		_, _ = fmt.Fprint(w, "\nEnvironment:\n  MCMON_COLOR=theme|ansi|16  use terminal ANSI 0-15 accent colours\n  NO_COLOR=1                 disable colour and styling (plain text)\n")
	}
	flag.Parse()
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "interval" {
			o.intervalExplicit = true
		}
	})

	if o.showVer {
		fmt.Println("mcmon", resolvedVersion())
		return
	}
	if o.interval <= 0 {
		o.interval = time.Second
	}
	domains, err := parseOnly(o.only)
	if err != nil {
		fail(err)
	}
	if o.cpuScale != "machine" && o.cpuScale != "core" {
		fail(fmt.Errorf("--cpu-scale must be machine or core"))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	src := newSources(o)

	if o.dumpJSON {
		d := dumpOnce(ctx, src, domains, o)
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(d); err != nil {
			fail(err)
		}
		return
	}
	if err := runTUI(ctx, src, domains, o); err != nil {
		fail(err)
	}
}

type sources struct {
	cpu     *cpu.Collector
	memory  *memory.Collector
	disk    *disk.Collector
	network *network.Collector
	gpu     *gpu.Feed
	proc    *process.Collector
	matcher *appmatch.Matcher
	svc     service.Collector
	zfs     *zfs.Collector
}

func newSources(o options) sources {
	reg := gpu.NewRegistry(gpu.NewSweeper(drmfd.SweeperOptions{
		ProcRoot:   o.procRoot,
		RescanIdle: o.gpuIdle,
	}),
		amd.NewWithOptions(amd.Options{SysRoot: o.sysRoot}),
		intel.NewWithOptions(intel.Options{SysRoot: o.sysRoot}),
		nvidia.NewWithOptions(nvidia.Options{ProcRoot: o.procRoot, SysRoot: o.sysRoot}),
	)
	reg.SetSysRoot(o.sysRoot)
	reg.SetSweepEvery(o.gpuEvery)
	return sources{
		cpu:     cpu.New(cpu.Options{ProcRoot: o.procRoot, SysRoot: o.sysRoot}),
		memory:  memory.New(memory.Options{ProcRoot: o.procRoot, SysRoot: o.sysRoot}),
		disk:    disk.New(disk.Options{ProcRoot: o.procRoot, SysRoot: o.sysRoot}),
		network: network.New(network.Options{ProcRoot: o.procRoot, SysRoot: o.sysRoot}),
		gpu:     gpu.NewCollector(reg),
		proc:    process.New(process.Options{ProcRoot: o.procRoot, CPUScale: o.cpuScale}),
		matcher: newMatcher(o),
		svc:     newServiceCollector(o),
		zfs:     zfs.New(zfs.Options{SysRoot: o.sysRoot}),
	}
}

// newServiceCollector connects to systemd (system + session bus) and wires the
// signal subscriptions; a missing bus degrades to a warning.
func newServiceCollector(o options) service.Collector {
	c := service.NewSystemd(service.Options{ProcRoot: o.procRoot, SysRoot: o.sysRoot})
	service.Start(c)
	return c
}

// newMatcher reads the XDG locations from the environment once.
func newMatcher(o options) *appmatch.Matcher {
	home := os.Getenv("HOME")
	dirs := appmatch.DataDirs(home, os.Getenv("XDG_DATA_HOME"), os.Getenv("XDG_DATA_DIRS"))
	extra := []string{"/var/lib/flatpak/exports/share", "/var/lib/snapd/desktop"}
	if home != "" {
		extra = append([]string{filepath.Join(home, ".local", "share", "flatpak", "exports", "share")}, extra...)
	}
	dirs = appendUniqueStrings(dirs, extra...)
	return appmatch.NewMatcher(appmatch.Options{
		ProcRoot: o.procRoot,
		SysRoot:  o.sysRoot,
		Home:     home,
		DataHome: os.Getenv("XDG_DATA_HOME"),
		DataDirs: dirs,
		PathEnv:  os.Getenv("PATH"),
		UID:      os.Getuid(),
	})
}

func appendUniqueStrings(base []string, extra ...string) []string {
	seen := make(map[string]bool, len(base)+len(extra))
	for _, s := range base {
		seen[s] = true
	}
	for _, s := range extra {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		base = append(base, s)
	}
	return base
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "mcmon:", err)
	os.Exit(1)
}

// killProcess signals a PID only after re-verifying its starttime against the
// value captured when the user confirmed the action: between confirmation and
// kill(2) the process may exit and its PID number be reused by an innocent
// bystander. The live re-read shrinks that window to microseconds.
func killProcess(procRoot string, pid uint32, sig string, startTicks uint64) error {
	live, ok := process.StartTicks(procRoot, pid)
	if !ok {
		return fmt.Errorf("pid %d exited before the signal", pid)
	}
	if live != startTicks {
		return fmt.Errorf("pid %d was reused; not signalling", pid)
	}
	s := syscall.SIGTERM
	if sig == "KILL" {
		s = syscall.SIGKILL
	}
	return syscall.Kill(int(pid), s)
}

// dumpOnce samples every enabled domain twice, one interval apart, and keeps
// the second sample: the first one only primes the rate baselines. Both passes
// walk the SAME sampler ladder, in the same order, so priming and sampling can
// never drift apart.
func dumpOnce(ctx context.Context, src sources, domains domainSet, o options) models.Dump {
	d := models.Dump{
		SchemaVersion: 1,
		At:            time.Now(),
		Hostname:      readTrim(filepath.Join(o.procRoot, "sys", "kernel", "hostname")),
		Kernel:        readTrim(filepath.Join(o.procRoot, "sys", "kernel", "osrelease")),
	}
	warn := map[string][]string{}
	addWarnings := func(domain string, w []string) {
		if len(w) > 0 {
			warn[domain] = append(warn[domain], w...)
		}
	}

	type sampler struct{ prime, sample func() }
	var ladder []sampler
	add := func(prime, sample func()) { ladder = append(ladder, sampler{prime, sample}) }

	if domains.has("cpu") {
		add(
			func() { _, _ = src.cpu.Collect(ctx, time.Now()); addWarnings("cpu", src.cpu.TakeWarnings()) },
			func() {
				s, _ := src.cpu.Collect(ctx, time.Now())
				d.CPU = &s
				addWarnings("cpu", src.cpu.TakeWarnings())
			})
	}
	if domains.has("memory") {
		add(
			func() { _, _ = src.memory.Collect(ctx, time.Now()); addWarnings("memory", src.memory.TakeWarnings()) },
			func() {
				s, _ := src.memory.Collect(ctx, time.Now())
				d.Memory = &s
				addWarnings("memory", src.memory.TakeWarnings())
			})
	}
	if domains.has("disk") {
		add(
			func() { _, _ = src.disk.Collect(ctx, time.Now()); addWarnings("disk", src.disk.TakeWarnings()) },
			func() {
				if s, err := src.disk.Collect(ctx, time.Now()); err == nil {
					d.Disks = s
				}
				addWarnings("disk", src.disk.TakeWarnings())
			})
	}
	if domains.has("network") {
		add(
			func() {
				_, _ = src.network.Collect(ctx, time.Now())
				addWarnings("network", src.network.TakeWarnings())
			},
			func() {
				if s, err := src.network.Collect(ctx, time.Now()); err == nil {
					d.Networks = s
				}
				addWarnings("network", src.network.TakeWarnings())
			})
	}
	if domains.has("gpu") {
		add(
			func() { _, _ = src.gpu.Collect(ctx, time.Now()); addWarnings("gpu", src.gpu.TakeWarnings()) },
			func() {
				if s, err := src.gpu.Collect(ctx, time.Now()); err == nil {
					d.GPUs = s
				}
				addWarnings("gpu", src.gpu.TakeWarnings())
				if b := src.gpu.Bindings(); len(b) > 0 {
					d.Bindings = b
				}
			})
	}
	if domains.has("processes") {
		add(
			func() { _, _ = src.proc.Collect(ctx, time.Now()); addWarnings("process", src.proc.TakeWarnings()) },
			func() {
				procs, err := src.proc.Collect(ctx, time.Now())
				if err == nil {
					var matcher *appmatch.Matcher
					if domains.has("apps") {
						matcher = src.matcher
					}
					table, dedupe := aggregator.Build(procs, d.GPUs, matcher, time.Now())
					d.Processes = &table
					if dedupe {
						warn["apps"] = append(warn["apps"], "app_dedupe=true")
					}
				}
				addWarnings("process", src.proc.TakeWarnings())
				if domains.has("apps") {
					addWarnings("apps", src.matcher.TakeWarnings())
				}
			})
	}
	if domains.has("services") {
		add(
			func() { _, _ = src.svc.Collect(ctx, time.Now()); addWarnings("service", service.TakeWarnings(src.svc)) },
			func() {
				svcs, err := src.svc.Collect(ctx, time.Now())
				if err == nil {
					// Mission Center shows per-service usage by looking the MainPID up
					// in the process map and merging its whole subtree.
					if d.Processes != nil {
						for i := range svcs {
							if !svcs[i].PID.OK {
								continue
							}
							u := aggregator.MergedUsage(d.Processes.Procs, svcs[i].PID.V, map[uint32]bool{})
							svcs[i].Usage = models.Some(u)
						}
					}
					d.Services = svcs
				}
				addWarnings("service", service.TakeWarnings(src.svc))
			})
	}

	for _, s := range ladder {
		s.prime()
	}
	time.Sleep(o.interval)
	for _, s := range ladder {
		s.sample()
	}
	if len(warn) > 0 {
		d.Warnings = warn
	}
	return d
}

func readTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// runTUI starts the interactive interface with one goroutine per domain.
func runTUI(ctx context.Context, src sources, domains domainSet, o options) error {
	// The collectors outlive tea.Program: they are cancelled here so that the
	// NVML/DRM teardown in Registry.Close cannot race an in-flight sample.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	f := tui.Feeds{}
	if domains.has("cpu") {
		f.CPU = make(chan collectors.Update[models.CPUSnapshot], 1)
	}
	if domains.has("memory") {
		f.Mem = make(chan collectors.Update[models.MemorySnapshot], 1)
	}
	if domains.has("disk") {
		f.Disk = make(chan collectors.Update[[]models.DiskSnapshot], 1)
		// ZFS pool topology backs the collapsed pool rows; it changes rarely,
		// so it runs on a slow cadence independent of the disk counters.
		f.ZFS = make(chan collectors.Update[[]models.ZFSPool], 1)
	}
	if domains.has("network") {
		f.Net = make(chan collectors.Update[[]models.NetSnapshot], 1)
	}
	if domains.has("gpu") {
		f.GPU = make(chan collectors.Update[[]models.GPUSnapshot], 1)
	}
	if domains.has("processes") {
		f.Proc = make(chan collectors.Update[models.ProcessTable], 1)
	}
	if domains.has("services") {
		f.Svc = make(chan collectors.Update[[]models.Service], 1)
	}

	// The GPU store lets the process table reuse the newest GPU snapshot
	// without sampling NVML twice.
	store := &gpuStore{feed: src.gpu, baseEvery: o.gpuEvery}
	// GPUVisible is separate from ProcVisible: the Performance tab shows GPU
	// utilisation (and, without CAP_PERFMON, Intel derives it from the fdinfo
	// sweep) but it does not need the process table at full rate.
	gpuVisible := &atomic.Bool{}
	gpuVisible.Store(true) // the TUI starts on Performance, which shows GPUs
	gpuProcsNeeded := &atomic.Bool{}
	gpuProcsNeeded.Store(true)
	store.active = gpuVisible
	store.procsNeeded = gpuProcsNeeded
	procVisible := &atomic.Bool{}
	procNeeded := &atomic.Bool{}
	procNeeded.Store(true)
	appsVisible := &atomic.Bool{}
	table := &processTable{proc: src.proc, gpu: store, matcher: src.matcher,
		apps: domains.has("apps"), active: procVisible,
		needed: procNeeded, appsActive: appsVisible}

	var (
		ovStore     *tui.OverviewStore
		initialOv   *tui.OverviewState
		pollCadence = o.interval
	)
	if cfgPath, err := tui.OverviewConfigPath(); err == nil {
		ovStore = tui.NewOverviewStore(cfgPath)
		loaded, ok, loadErr := tui.LoadOverviewState(cfgPath, o.interval)
		if loadErr != nil {
			fmt.Fprintf(os.Stderr, "mcmon: ignoring unreadable overview config %s: %v\n", cfgPath, loadErr)
		} else if ok {
			if o.intervalExplicit {
				loaded.Config.Interval = o.interval
			} else if loaded.Config.Interval > 0 {
				pollCadence = loaded.Config.Interval
			}
			initialOv = &loaded
		}
	}

	cadence := collectors.NewCadence(pollCadence)

	actions := tui.Actions{
		Kill: func(pid uint32, sig string, startTicks uint64) error {
			return killProcess(o.procRoot, pid, sig, startTicks)
		},
		Service: func(svc models.Service, action string) error {
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			return src.svc.Do(ctx, svc, service.Action(action))
		},
		Logs: func(svc models.Service) ([]string, error) {
			ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			return src.svc.Logs(ctx, svc, 5)
		},
	}
	if ovStore != nil {
		actions.SaveOverview = ovStore.Save
	}

	// Build the model before launching collectors so ProcNeeded/GPUProcsNeeded
	// reflect any restored Overview state (such as TopProcs=0) on tick 0.
	model := tui.New(tui.Options{Feeds: f, Actions: actions,
		Hostname: readTrim(filepath.Join(o.procRoot, "sys", "kernel", "hostname")), Interval: o.interval,
		SetInterval: cadence.Set, InitialOverview: initialOv,
		ProcVisible: procVisible, GPUVisible: gpuVisible,
		ProcNeeded: procNeeded, AppsVisible: appsVisible, GPUProcsNeeded: gpuProcsNeeded})

	group := &feedGroup{}
	start := group.start
	if f.CPU != nil {
		start(func() { collectors.RunWithCadence[models.CPUSnapshot](ctx, src.cpu, cadence, f.CPU) })
	}
	if f.Mem != nil {
		start(func() { collectors.RunWithCadence[models.MemorySnapshot](ctx, src.memory, cadence, f.Mem) })
	}
	if f.Disk != nil {
		start(func() { collectors.RunWithCadence[[]models.DiskSnapshot](ctx, src.disk, cadence, f.Disk) })
	}
	if f.ZFS != nil {
		start(func() { collectors.Run[[]models.ZFSPool](ctx, src.zfs, 10*time.Second, f.ZFS) })
	}
	if f.Net != nil {
		start(func() { collectors.RunWithCadence[[]models.NetSnapshot](ctx, src.network, cadence, f.Net) })
	}
	if f.GPU != nil {
		start(func() { collectors.RunWithCadence[[]models.GPUSnapshot](ctx, store, cadence, f.GPU) })
	}
	if f.Proc != nil {
		start(func() { collectors.RunWithCadence[models.ProcessTable](ctx, table, cadence, f.Proc) })
	}
	if f.Svc != nil {
		start(func() { runServices(ctx, src.svc, table, f.Svc) })
	}

	finalModel, runErr := tea.NewProgram(model, tea.WithContext(ctx)).Run()
	if ovStore != nil {
		if fm, ok := finalModel.(tui.Model); ok && fm.OverviewDirty() {
			if err := ovStore.Flush(fm.OverviewState()); err != nil {
				fmt.Fprintf(os.Stderr, "mcmon: failed to save overview config: %v\n", err)
			}
		}
	}

	// Stop the collectors and WAIT for them before tearing down the device
	// handles: closing NVML under a running sample is undefined behaviour.
	// If a runner is stuck past the deadline, leave the handles open and let
	// process exit reclaim them — closing anyway would be the very UB the
	// wait exists to prevent.
	cancel()
	if group.wait(5 * time.Second) {
		src.gpu.Registry().Close()
	} else {
		fmt.Fprintln(os.Stderr, "mcmon: collectors did not stop within 5s; leaving device handles open")
	}
	// Closing the bus connections also unblocks any stuck D-Bus call and
	// stops the signal pumps; godbus answers in-flight calls with an error.
	service.Close(src.svc)

	return runErr
}

// feedGroup tracks the per-domain goroutines so teardown can wait for them.
type feedGroup struct {
	wg sync.WaitGroup
}

func (g *feedGroup) start(fn func()) {
	g.wg.Go(func() {
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(os.Stderr, "mcmon: feed goroutine panicked: %v\n", r)
			}
		}()
		fn()
	})
}

// wait blocks until every runner has returned, or the timeout expires.
func (g *feedGroup) wait(timeout time.Duration) bool {
	done := make(chan struct{})
	go func() {
		g.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}

// gpuStore publishes the newest GPU snapshot for the process table.
type gpuStore struct {
	feed        *gpu.Feed
	ptr         atomic.Pointer[[]models.GPUSnapshot]
	active      *atomic.Bool
	procsNeeded *atomic.Bool
	baseEvery   int // the user's --gpu-proc-every, never silently discarded
}

// idleSweepEvery thins the fdinfo walk when no tab displays GPU utilisation or
// per-process GPU data (only Services does that). It is a floor on top of the
// user's cadence, not a replacement for it.
const idleSweepEvery = 5

func (g *gpuStore) Name() string { return "gpu" }

func (g *gpuStore) Collect(ctx context.Context, now time.Time) ([]models.GPUSnapshot, error) {
	if g.active != nil {
		every := g.baseEvery
		if !g.active.Load() && every < idleSweepEvery {
			every = idleSweepEvery
		}
		g.feed.Registry().SetSweepEvery(every)
	}
	if g.procsNeeded != nil {
		g.feed.Registry().SetProcsNeeded(g.procsNeeded.Load())
	}
	snaps, err := g.feed.Collect(ctx, now)
	if err == nil {
		g.ptr.Store(&snaps)
	}
	return snaps, err
}

func (g *gpuStore) TakeWarnings() []string { return g.feed.TakeWarnings() }

// processTable merges the process collector with the newest GPU snapshot and
// the app matcher, producing models.ProcessTable for the TUI.
type processTable struct {
	proc       *process.Collector
	gpu        *gpuStore
	matcher    *appmatch.Matcher
	apps       bool
	active     *atomic.Bool // nil: always sample
	needed     *atomic.Bool // nil: always needed; false skips /proc scanning
	appsActive *atomic.Bool // nil: run matcher whenever apps is enabled

	lastAt    time.Time
	lastTable models.ProcessTable
	skipped   bool
	// pub publishes the newest table for the services runner, which merges
	// per-service subtree usage from it on its own goroutine.
	pub atomic.Pointer[models.ProcessTable]
}

// idleRefresh is how often the process table is sampled while no tab shows it.
// The GPU detail pane reads it for its top-process list, so it is never frozen.
const idleRefresh = 5 * time.Second

func (*processTable) Name() string { return "processes" }

func (p *processTable) Collect(ctx context.Context, now time.Time) (models.ProcessTable, error) {
	if p.needed != nil && !p.needed.Load() && !p.lastAt.IsZero() {
		p.skipped = true
		return p.lastTable, nil
	}
	if !p.skipped && p.active != nil && !p.active.Load() && !p.lastAt.IsZero() && now.Sub(p.lastAt) < idleRefresh {
		return p.lastTable, nil
	}
	p.skipped = false
	p.lastAt = now
	procs, err := p.proc.Collect(ctx, now)
	var gpus []models.GPUSnapshot
	if p.gpu != nil {
		if v := p.gpu.ptr.Load(); v != nil {
			gpus = *v
		}
	}
	var m *appmatch.Matcher
	if p.apps && (p.appsActive == nil || p.appsActive.Load()) {
		m = p.matcher
	}
	table, _ := aggregator.Build(procs, gpus, m, now)
	p.lastTable = table
	p.pub.Store(&table)
	return table, err
}

func (p *processTable) TakeWarnings() []string {
	w := p.proc.TakeWarnings()
	if p.apps && p.matcher != nil {
		w = append(w, p.matcher.TakeWarnings()...)
	}
	return w
}

// runServices polls every 5 s and refreshes immediately when a signal asks for
// it. It never blocks the consumer (latest-wins, capacity-1 channel). Per-service
// usage is merged from the newest published process table, exactly as the JSON
// dump does, so the TUI and --dump-json report the same numbers.
func runServices(ctx context.Context, c service.Collector, tables *processTable, out chan collectors.Update[[]models.Service]) {
	emit := func(seq *uint64) {
		now := time.Now()
		snaps, err := collectServices(ctx, c, now)
		if ctx.Err() != nil {
			return
		}
		if tables != nil {
			if tp := tables.pub.Load(); tp != nil {
				for i := range snaps {
					if !snaps[i].PID.OK {
						continue
					}
					u := aggregator.MergedUsage(tp.Procs, snaps[i].PID.V, map[uint32]bool{})
					snaps[i].Usage = models.Some(u)
				}
			}
		}
		*seq++
		u := collectors.Update[[]models.Service]{Name: c.Name(), Snap: snaps, Err: err,
			Seq: *seq, At: now, Warnings: service.TakeWarnings(c)}
		select {
		case out <- u:
		default:
			select {
			case <-out:
			default:
			}
			select {
			case out <- u:
			default:
			}
		}
	}
	var seq uint64
	emit(&seq)
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			emit(&seq)
		case <-c.Changes():
			emit(&seq)
		}
	}
}

// collectServices contains a panicking services collector (same policy as
// collectors.safeCollect, which is generic over the plain Collector contract).
func collectServices(ctx context.Context, c service.Collector, now time.Time) (snaps []models.Service, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("collector %s panicked: %v", c.Name(), r)
		}
	}()
	return c.Collect(ctx, now)
}
