package commands

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"aegis/clients/cli/internal/formatter"
)

const monitorUsage = `monitor <subcommand>

Subcommands:
  ps [--all]                 list Docker containers (--all: include stopped)
  logs [--tail 100] <id>     show the last lines of container logs
  system                     show server system metrics`

// runMonitor — диспетчер подкоманд `aegis-cli monitor ...`.
func runMonitor(ctx context.Context, a *app, args []string) error {
	if len(args) == 0 {
		fmt.Fprintf(a.stderr, "Usage: aegis-cli %s\n", monitorUsage)
		return usagef("monitor: subcommand is required")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "ps", "containers":
		return monitorPS(ctx, a, rest)
	case "logs":
		return monitorLogs(ctx, a, rest)
	case "system", "sys":
		return monitorSystem(ctx, a, rest)
	case "-h", "--help", "help":
		fmt.Fprintf(a.stdout, "Usage: aegis-cli %s\n", monitorUsage)
		return nil
	}
	return usagef("monitor: unknown subcommand %q", sub)
}

func monitorPS(ctx context.Context, a *app, args []string) error {
	fs := a.newFlagSet("monitor ps", "monitor ps [--all]")
	all := fs.Bool("all", false, "include stopped containers")
	fs.BoolVar(all, "a", false, "shorthand for --all")
	if _, err := parseArgs(fs, args); err != nil {
		return err
	}
	c, err := a.api()
	if err != nil {
		return err
	}
	containers, err := c.Containers(ctx, *all)
	if err != nil {
		return err
	}
	return a.print(containers, func() error {
		if len(containers) == 0 {
			_, err := fmt.Fprintln(a.stdout, "no containers")
			return err
		}
		rows := make([][]string, 0, len(containers))
		for _, ct := range containers {
			rows = append(rows, []string{ct.ID, ct.Name, ct.Image, ct.State, ct.Status})
		}
		return formatter.WriteTable(a.stdout, []string{"ID", "NAME", "IMAGE", "STATE", "STATUS"}, rows)
	})
}

func monitorLogs(ctx context.Context, a *app, args []string) error {
	fs := a.newFlagSet("monitor logs", "monitor logs [--tail 100] <container>")
	tail := fs.Int("tail", 100, "number of lines from the end of the log")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usagef("monitor logs: expected exactly one <container>")
	}
	if *tail < 1 {
		return usagef("monitor logs: --tail must be positive")
	}
	c, err := a.api()
	if err != nil {
		return err
	}
	logs, err := c.ContainerLogs(ctx, pos[0], *tail)
	if err != nil {
		return err
	}
	return a.print(logs, func() error {
		for _, l := range logs.Lines {
			prefix := ""
			if l.Stream == "stderr" {
				prefix = "[stderr] "
			}
			if _, err := fmt.Fprintf(a.stdout, "%s%s\n", prefix, l.Text); err != nil {
				return err
			}
		}
		return nil
	})
}

func monitorSystem(ctx context.Context, a *app, args []string) error {
	fs := a.newFlagSet("monitor system", "monitor system")
	if _, err := parseArgs(fs, args); err != nil {
		return err
	}
	c, err := a.api()
	if err != nil {
		return err
	}
	info, err := c.System(ctx)
	if err != nil {
		return err
	}
	return a.print(info, func() error {
		docker := "unavailable"
		if info.DockerOK {
			docker = "ok"
		}
		return formatter.WriteKV(a.stdout, [][2]string{
			{"Version", info.Version},
			{"Hostname", info.Hostname},
			{"Platform", info.OS + "/" + info.Arch},
			{"CPUs", strconv.Itoa(info.CPUs)},
			{"Goroutines", strconv.Itoa(info.Goroutines)},
			{"Memory (heap)", formatter.Bytes(info.MemAllocBytes)},
			{"Memory (sys)", formatter.Bytes(info.MemSysBytes)},
			{"Started", formatter.Time(info.StartedAt)},
			{"Uptime", (time.Duration(info.UptimeSeconds) * time.Second).String()},
			{"Docker", docker},
		})
	})
}
