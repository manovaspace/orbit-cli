package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestServicesCommandsAreNotServerOnly keeps up, down and services available on macOS, where the
// native services run. `dev up` and `dev down` stay server-only; they are a different path.
func TestServicesCommandsAreNotServerOnly(t *testing.T) {
	root := newRootCmd()
	for _, path := range [][]string{{"up"}, {"down"}, {"services"}} {
		cmd, _, err := root.Find(path)
		if err != nil {
			t.Fatalf("find %v: %v", path, err)
		}
		if got, ok := serverOnlyPath(cmd); ok {
			t.Errorf("%v is server-only under %q", path, got)
		}
	}
}

func TestUpAndDownJSONExternalServices(t *testing.T) {
	dir := t.TempDir()
	machineFile := filepath.Join(dir, "machine.yaml")
	if err := os.WriteFile(machineFile, []byte("workspace: "+dir+"\nservices: external\n"), 0o644); err != nil {
		t.Fatalf("write machine.yaml: %v", err)
	}
	prevMachinePath := machinePath
	machinePath = func() string { return machineFile }
	t.Cleanup(func() { machinePath = prevMachinePath })

	for _, tc := range []struct {
		name string
		arg  string
		key  string
	}{
		{name: "up", arg: "up", key: "actions"},
		{name: "down", arg: "down", key: "stopped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := new(bytes.Buffer)
			cmd := newRootCmdForTest(t)
			cmd.SetOut(out)
			cmd.SetErr(new(bytes.Buffer))
			cmd.SetArgs([]string{tc.arg, "--json"})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("%s --json: %v\n%s", tc.arg, err, out.String())
			}
			env := requireEnvelope(t, out)
			data := envelopeData(t, env)
			if ext, ok := data["external"].(bool); !ok || !ext {
				t.Errorf("external = %v, want true", data["external"])
			}
			if arr, ok := data[tc.key].([]any); !ok || len(arr) != 0 {
				t.Errorf("%s = %T %v, want empty array", tc.key, data[tc.key], data[tc.key])
			}
		})
	}
}

func TestUpAndDownJSONFailureEnvelope(t *testing.T) {
	badFile := filepath.Join(t.TempDir(), "machine.yaml")
	if err := os.WriteFile(badFile, []byte("services: [broken\n"), 0o644); err != nil {
		t.Fatalf("write bad machine.yaml: %v", err)
	}
	prevMachinePath := machinePath
	machinePath = func() string { return badFile }
	t.Cleanup(func() { machinePath = prevMachinePath })

	for _, arg := range []string{"up", "down"} {
		t.Run(arg, func(t *testing.T) {
			out := new(bytes.Buffer)
			cmd := newRootCmdForTest(t)
			cmd.SetOut(out)
			cmd.SetErr(new(bytes.Buffer))
			cmd.SetArgs([]string{arg, "--json"})
			if err := cmd.Execute(); err == nil {
				t.Fatalf("expected %s --json to fail when machine.yaml is invalid", arg)
			}
			var env struct {
				SchemaVersion int  `json:"schemaVersion"`
				OK            bool `json:"ok"`
				Error         *struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(out.Bytes(), &env); err != nil {
				t.Fatalf("unmarshal failure envelope: %v\n%s", err, out.String())
			}
			if env.SchemaVersion != 2 || env.OK || env.Error == nil {
				t.Errorf("unexpected failure envelope: %+v", env)
			}
		})
	}
}
