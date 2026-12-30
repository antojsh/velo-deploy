package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"velo-deploy/internal/config"
)

func TestParseGlobals(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		want        globalFlags
		wantRest    []string
		wantErrText string
	}{
		{
			name:     "global flags before command",
			args:     []string{"--config", "/tmp/velo.json", "--no-color", "deploy", "repo"},
			want:     globalFlags{configPath: "/tmp/velo.json", noColor: true},
			wantRest: []string{"deploy", "repo"},
		},
		{
			name:     "config equals form",
			args:     []string{"--config=/tmp/velo.json", "list"},
			want:     globalFlags{configPath: "/tmp/velo.json"},
			wantRest: []string{"list"},
		},
		{
			name:     "global help before command",
			args:     []string{"-h", "deploy"},
			want:     globalFlags{help: true},
			wantRest: []string{"deploy"},
		},
		{
			name:     "terminator preserves following flags as command args",
			args:     []string{"--", "deploy", "--help"},
			wantRest: []string{"deploy", "--help"},
		},
		{
			name:        "unknown short flag before command",
			args:        []string{"-x", "deploy"},
			wantErrText: "unknown flag: -x",
		},
		{
			name:        "unknown long flag before command",
			args:        []string{"--unknown", "deploy"},
			wantErrText: "unknown flag: --unknown",
		},
		{
			name:        "config path is missing",
			args:        []string{"--config"},
			wantErrText: "--config requires a path",
		},
		{
			name:        "config path is empty",
			args:        []string{"--config="},
			wantErrText: "--config requires a path",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, rest, err := parseGlobals(tt.args)
			if tt.wantErrText != "" {
				require.EqualError(t, err, tt.wantErrText)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantRest, rest)
		})
	}
}

func TestCommandFlagValueErrors(t *testing.T) {
	tests := []struct {
		name        string
		command     func() int
		wantErrText string
	}{
		{
			name:        "deploy rejects nonnumeric port",
			command:     func() int { return cmdDeploy(nil, []string{"https://example.test/repo", "--port", "abc"}) },
			wantErrText: "--port must be an integer",
		},
		{
			name:        "deploy rejects missing port value",
			command:     func() int { return cmdDeploy(nil, []string{"https://example.test/repo", "--port"}) },
			wantErrText: "--port requires a value",
		},
		{
			name:        "deploy rejects nonpositive port",
			command:     func() int { return cmdDeploy(nil, []string{"https://example.test/repo", "--port=0"}) },
			wantErrText: "--port must be greater than zero",
		},
		{
			name:        "add rejects missing string value",
			command:     func() int { return cmdAdd(nil, []string{"demo", "/tmp/demo", "--domain"}) },
			wantErrText: "--domain requires a value",
		},
		{
			name:        "logs rejects nonnumeric line count",
			command:     func() int { return cmdLogs(nil, []string{"demo", "--lines", "nope"}) },
			wantErrText: "--lines must be an integer",
		},
		{
			name:        "logs rejects missing line count",
			command:     func() int { return cmdLogs(nil, []string{"demo", "--lines"}) },
			wantErrText: "--lines requires a value",
		},
		{
			name:        "logs treats help after a value flag as invalid integer input",
			command:     func() int { return cmdLogs(nil, []string{"demo", "--lines", "--help"}) },
			wantErrText: "--lines must be an integer",
		},
		{
			name:        "logs rejects nonpositive line count",
			command:     func() int { return cmdLogs(nil, []string{"demo", "--lines=0"}) },
			wantErrText: "--lines must be greater than zero",
		},
		{
			name:        "daemon rejects invalid port",
			command:     func() int { return cmdDaemon(&config.Config{}, []string{"--port", "abc"}) },
			wantErrText: "--port must be an integer",
		},
		{
			name:        "daemon rejects missing port",
			command:     func() int { return cmdDaemon(&config.Config{}, []string{"--port"}) },
			wantErrText: "--port requires a value",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, _, stderr := captureCommandOutput(t, tt.command)
			assert.Equal(t, exitUsage, code)
			assert.Contains(t, stderr, tt.wantErrText)
		})
	}
}

func TestPrintCommandHelp(t *testing.T) {
	tests := []struct {
		command string
		want    string
	}{
		{command: "deploy", want: "Usage: velo-deploy deploy <repo-url>"},
		{command: "add", want: "Usage: velo-deploy add <name> <path>"},
		{command: "list", want: "--json"},
		{command: "restart", want: "Usage: velo-deploy restart <name>"},
		{command: "stop", want: "Usage: velo-deploy stop <name>"},
		{command: "logs", want: "--lines COUNT"},
		{command: "remove", want: "--purge"},
		{command: "daemon", want: "--secret SECRET"},
	}

	for _, tt := range tests {
		t.Run(tt.command, func(t *testing.T) {
			var output bytes.Buffer
			printCommandHelp(&output, tt.command)
			assert.Contains(t, output.String(), tt.want)
		})
	}

	var fallback bytes.Buffer
	printCommandHelp(&fallback, "unknown")
	assert.Contains(t, fallback.String(), "Commands:")
}

func TestRunHelpDoesNotRequireConfigOrRoot(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "help command with target", args: []string{"help", "deploy"}, want: "Usage: velo-deploy deploy <repo-url>"},
		{name: "subcommand help flag", args: []string{"deploy", "--help"}, want: "Usage: velo-deploy deploy <repo-url>"},
		{name: "root help flag", args: []string{"--help"}, want: "Commands:"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := captureCommandOutput(t, func() int { return run(tt.args) })
			assert.Equal(t, exitOK, code)
			assert.Contains(t, stdout, tt.want)
			assert.Empty(t, stderr)
		})
	}
}

func captureCommandOutput(t *testing.T, command func() int) (int, string, string) {
	t.Helper()

	tempDir := t.TempDir()
	stdoutFile, err := os.Create(filepath.Join(tempDir, "stdout"))
	require.NoError(t, err)
	stderrFile, err := os.Create(filepath.Join(tempDir, "stderr"))
	require.NoError(t, err)

	originalStdout, originalStderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = stdoutFile, stderrFile
	defer func() {
		os.Stdout, os.Stderr = originalStdout, originalStderr
	}()

	code := command()
	require.NoError(t, stdoutFile.Close())
	require.NoError(t, stderrFile.Close())
	os.Stdout, os.Stderr = originalStdout, originalStderr

	stdout, err := os.ReadFile(stdoutFile.Name())
	require.NoError(t, err)
	stderr, err := os.ReadFile(stderrFile.Name())
	require.NoError(t, err)
	return code, string(stdout), string(stderr)
}
