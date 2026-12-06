// Copyright 2026, Pulumi Corporation.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"

	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"
)

// prebuiltProgram writes a shell script that stands for a program built ahead
// of time: it writes what it saw (its working directory and the engine's
// variables) into seen.txt beside it, then exits with exitCode. It uses only
// the shell's own commands, so it runs with an empty PATH.
func prebuiltProgram(t *testing.T, exitCode int) (dir, program string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the prebuilt program is a shell script")
	}

	dir = t.TempDir()
	program = filepath.Join(dir, "program")
	script := "#!/bin/sh\n" +
		"{ echo \"pwd=$(pwd)\"; echo \"monitor=$PULUMI_MONITOR\"; " +
		"echo \"project=$PULUMI_PROJECT\"; echo \"stack=$PULUMI_STACK\"; " +
		"echo \"root=$PULUMI_ROOT_DIRECTORY\"; } > '" + filepath.Join(dir, "seen.txt") + "'\n" +
		"exit " + strconv.Itoa(exitCode) + "\n"
	//nolint:gosec // The test's own script must be executable.
	require.NoError(t, os.WriteFile(program, []byte(script), 0o700))
	return dir, program
}

// runRequest is a run of the program in dir with the given runtime options.
func runRequest(t *testing.T, dir string, options map[string]any) *pulumirpc.RunRequest {
	t.Helper()
	opts, err := structpb.NewStruct(options)
	require.NoError(t, err)

	return &pulumirpc.RunRequest{
		MonitorAddress: "127.0.0.1:1",
		Project:        "board-participants",
		Stack:          "board",
		Pwd:            dir,
		Info: &pulumirpc.ProgramInfo{
			RootDirectory:    dir,
			ProgramDirectory: dir,
			EntryPoint:       ".",
			Options:          opts,
		},
	}
}

func TestParseOptions(t *testing.T) {
	t.Parallel()

	none, err := parseOptions(map[string]any{})
	require.NoError(t, err)
	assert.Equal(t, rustOptions{}, none)

	named, err := parseOptions(map[string]any{"binary": "/opt/program"})
	require.NoError(t, err)
	assert.Equal(t, rustOptions{binary: "/opt/program"}, named)

	_, err = parseOptions(map[string]any{"binary": 7.0})
	assert.EqualError(t, err, "binary option must be a string")
}

// A program built ahead runs as it is, with the engine's variables, in the
// working directory the engine gives, and with no cargo on PATH.
func TestRunStartsTheBinaryWithoutCargo(t *testing.T) {
	dir, program := prebuiltProgram(t, 0)
	t.Setenv("PATH", t.TempDir())
	host := newLanguageHost("127.0.0.1:2")

	response, err := host.Run(t.Context(), runRequest(t, dir, map[string]any{"binary": program}))

	require.NoError(t, err)
	assert.Equal(t, &pulumirpc.RunResponse{}, response)
	seen, err := os.ReadFile(filepath.Join(dir, "seen.txt"))
	require.NoError(t, err)
	// The shell prints the directory with its links resolved, e.g. /private/var on macOS.
	workingDir, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	assert.Equal(t, "pwd="+workingDir+"\nmonitor=127.0.0.1:1\nproject=board-participants\n"+
		"stack=board\nroot="+dir+"\n", string(seen))
}

// A prebuilt program that exits 32 already told the engine what failed, as a
// program cargo runs does.
func TestRunBailsWhenTheBinaryReportedItsError(t *testing.T) {
	dir, program := prebuiltProgram(t, exitStatusLoggedError)
	host := newLanguageHost("127.0.0.1:2")

	response, err := host.Run(t.Context(), runRequest(t, dir, map[string]any{"binary": program}))

	require.NoError(t, err)
	assert.Equal(t, &pulumirpc.RunResponse{Bail: true}, response)
}

func TestRunRefusesABinaryThatIsNotThere(t *testing.T) {
	dir := t.TempDir()
	host := newLanguageHost("127.0.0.1:2")
	missing := filepath.Join(dir, "missing")

	_, err := host.Run(t.Context(), runRequest(t, dir, map[string]any{"binary": missing}))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "unable to find '"+missing+"' executable")
}

// About names the prebuilt program and asks nothing of cargo, which a run
// with the binary option does not need.
func TestAboutNamesTheBinaryWithoutCargo(t *testing.T) {
	dir, program := prebuiltProgram(t, 0)
	t.Setenv("PATH", t.TempDir())
	host := newLanguageHost("127.0.0.1:2")
	opts, err := structpb.NewStruct(map[string]any{"binary": program})
	require.NoError(t, err)

	response, err := host.About(t.Context(), &pulumirpc.AboutRequest{
		Info: &pulumirpc.ProgramInfo{RootDirectory: dir, ProgramDirectory: dir, Options: opts},
	})

	require.NoError(t, err)
	assert.Equal(t, program, response.GetExecutable())
}
