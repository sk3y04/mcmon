package service

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/example/mcmon/internal/models"
)

// journalTimeout bounds a log query so a stuck journal never blocks the UI.
const journalTimeout = 2 * time.Second

// Logs returns at most n recent journal lines of the unit (spec 1.12).
func (c *systemdCollector) Logs(ctx context.Context, svc models.Service, n int) ([]string, error) {
	if n <= 0 || n > 5 {
		n = 5
	}
	args := []string{"-u", svc.Name, "-b", "-n", strconv.Itoa(n), "-o", "cat", "--no-pager"}
	if svc.Scope == models.ScopeUser {
		args = append(args, "--user")
	}
	cctx, cancel := context.WithTimeout(ctx, journalTimeout)
	defer cancel()
	out, err := exec.CommandContext(cctx, "journalctl", args...).Output()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, exec.ErrWaitDelay) {
			c.warnOnceGlobal("journalctl", "services: journalctl not available (%v)", err)
		}
		// journalctl writes a usable prefix even when it exits non-zero.
		if len(out) == 0 {
			return nil, err
		}
	}
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil, nil
	}
	return lines, nil
}

func (c *systemdCollector) warnOnceGlobal(key, format string, args ...any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.warned[key] {
		return
	}
	c.warned[key] = true
	c.warnings = append(c.warnings, fmt.Sprintf(format, args...))
}
