package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/example/mcmon/internal/collectors"
	"github.com/example/mcmon/internal/models"
	"github.com/example/mcmon/internal/tui"
)

type nopCPU struct{}

func (nopCPU) Name() string { return "cpu" }
func (nopCPU) Collect(context.Context, time.Time) (models.CPUSnapshot, error) {
	return models.CPUSnapshot{}, nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	f := tui.Feeds{CPU: make(chan collectors.Update[models.CPUSnapshot], 1)}
	go collectors.Run[models.CPUSnapshot](ctx, nopCPU{}, time.Second, f.CPU)
	if _, err := tea.NewProgram(tui.New(f), tea.WithContext(ctx)).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
