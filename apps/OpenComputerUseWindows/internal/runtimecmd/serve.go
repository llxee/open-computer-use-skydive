package runtimecmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
	"io"
)

const usageText = `Usage:
  open-computer-use.exe runtime serve
  open-computer-use.exe runtime start
  open-computer-use.exe runtime status
  open-computer-use.exe runtime stop
  open-computer-use.exe runtime capabilities
  open-computer-use.exe runtime diagnostics [--json]

Serve the Skydive realtime v0.1 control plane over an authenticated local Windows
named pipe and the ocu.control DataChannel, report truthful runtime status, or
request graceful shutdown. diagnostics prints one sanitized, read-only health
document (runtime/helper/status/capabilities/limitations) without secrets, raw
logs, media, or user paths; it never starts capture or connects to the pipe.
WebRTC signaling uses provisional loopback-only ICE pending S1. Media capture
requires the native helper and in-memory capture grant approved through the ui
pipe; observe/actions use the PowerShell backend with global input disabled.
Unimplemented capabilities are reported as unavailable.
`

// HelpText returns the runtime subcommand help. It is also exposed through
// "help runtime" without changing the legacy top-level help text.
func HelpText() string {
	return usageText
}

func writeStatus(stdout io.Writer, status Status) error {
	encoded, err := json.MarshalIndent(status, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, string(encoded))
	return err
}

// Run handles the dedicated "runtime" CLI route. Only this route discovers the
// runtime endpoint, serves the named pipe, or signals runtime shutdown.
func Run(args []string, stdout io.Writer, version string) error {
	if len(args) == 0 {
		return errors.New(usageText)
	}

	switch args[0] {
	case "-h", "--help", "help":
		if len(args) > 1 {
			return errors.New("runtime help accepts no arguments")
		}
		fmt.Fprint(stdout, HelpText())
		return nil
	case "serve", "start":
		if len(args) > 1 {
			if len(args) == 2 && (args[1] == "-h" || args[1] == "--help") {
				fmt.Fprint(stdout, HelpText())
				return nil
			}
			return fmt.Errorf("runtime %s accepts no arguments", args[0])
		}
		return serveRuntime(version)
	case "capabilities":
		if len(args) > 1 {
			if len(args) == 2 && (args[1] == "-h" || args[1] == "--help") {
				fmt.Fprint(stdout, HelpText())
				return nil
			}
			return errors.New("runtime capabilities accepts no arguments")
		}
		report := map[string]any{
			"protocolVersion":       ProtocolVersion,
			"profile":               Profile,
			"availableSpecVersions": []string{rtproto.SpecVersionV1, rtproto.SpecVersionV2},
			"capabilities":          probeCapabilities(),
			"extensions":            rtproto.ExtensionCapabilities(),
		}
		encoded, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, string(encoded))
		return nil
	case "status":
		if len(args) > 1 {
			if len(args) == 2 && (args[1] == "-h" || args[1] == "--help") {
				fmt.Fprint(stdout, HelpText())
				return nil
			}
			return errors.New("runtime status accepts no arguments")
		}
		return writeStatus(stdout, probeStatus(version))
	case "diagnostics":
		return runDiagnosticsCommand(args[1:], stdout, version)
	case "stop":
		if len(args) > 1 {
			if len(args) == 2 && (args[1] == "-h" || args[1] == "--help") {
				fmt.Fprint(stdout, HelpText())
				return nil
			}
			return errors.New("runtime stop accepts no arguments")
		}
		if err := stopRuntime(); err != nil {
			return err
		}
		return writeStatus(stdout, probeStatus(version))
	default:
		return fmt.Errorf("unknown runtime command: %s\n\n%s", args[0], usageText)
	}
}
