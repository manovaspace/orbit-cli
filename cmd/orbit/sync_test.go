package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/manovaspace/orbit-cli/pkg/output"
	"github.com/manovaspace/orbit-cli/pkg/render"
	workspacedomain "github.com/manovaspace/orbit-cli/pkg/workspace/domain"
)

func TestSummarizeSyncResultsClassifiesErrorBeforeSkipped(t *testing.T) {
	summary := summarizeSyncResults([]workspacedomain.SyncResult{
		{Name: "a", Success: true, FastForwarded: true},
		{Name: "b", Success: true},
		{Name: "c", SkippedReason: workspacedomain.SkipUncommitted},
		{Name: "d", SkippedReason: workspacedomain.SkipNotFastForward},
		{Name: "e", Error: "CONFLICT"},
		{Name: "f", SkippedReason: workspacedomain.SkipNotFastForward, Error: "CONFLICT"},
	})
	if summary.Updated != 1 || summary.UpToDate != 1 || summary.Skipped != 2 || summary.Failed != 2 {
		t.Fatalf("summary = %+v, want updated=1 upToDate=1 skipped=2 failed=2", summary)
	}
}

func TestRenderSyncResultIncludesAssetErrorInFailedCount(t *testing.T) {
	var buf bytes.Buffer
	p := render.NewPrinter(&buf)
	renderSyncResult(p, "all", []workspacedomain.SyncResult{
		{Name: "repo-a", Path: "repo-a", Success: true},
	}, "R2 timeout", false, nil)
	if err := p.Err(); err != nil {
		t.Fatalf("render err: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "Assets: R2 timeout") {
		t.Fatalf("missing asset error line in:\n%s", out)
	}
	if !strings.Contains(out, "1 failed") {
		t.Fatalf("expected 1 failed in summary:\n%s", out)
	}
}

func TestSyncCmdAssetFailurePreservesJSONDataAndTextSummary(t *testing.T) {
	for _, mode := range []string{"text", "json"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("HOME", t.TempDir())
			t.Setenv("ORBIT_WORKSPACE", root)
			t.Setenv("ORBIT_R2_ACCOUNT_ID", "")
			t.Setenv("ORBIT_R2_ACCESS_KEY_ID", "")
			t.Setenv("ORBIT_R2_SECRET_ACCESS_KEY", "")
			t.Setenv("ORBIT_R2_BUCKET", "")
			manifest := writeBatch1Manifest(t, root, batch1Manifest)

			repoDir := filepath.Join(root, "missing-repo")
			if err := os.MkdirAll(repoDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(repoDir, "orbit-assets.yaml"), []byte("version: 1\nassets: []\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			args := []string{"sync", "all", "--manifest", manifest}
			if mode == "json" {
				args = append(args, "--json")
			}
			out, err := runRootForTest(t, args...)
			if err == nil {
				t.Fatal("expected sync to fail")
			}

			if mode == "text" {
				if !strings.Contains(out, "Assets:") {
					t.Errorf("missing asset error in text output:\n%s", out)
				}
				if !strings.Contains(out, "2 failed") {
					t.Errorf("expected 2 failed in text output:\n%s", out)
				}
				return
			}

			var env struct {
				output.Envelope
				Data syncJSON `json:"data"`
			}
			if jerr := json.Unmarshal([]byte(out), &env); jerr != nil {
				t.Fatalf("unmarshal json: %v\n%s", jerr, out)
			}
			if env.OK {
				t.Fatalf("expected ok=false, got true")
			}
			if env.Data.AssetError == "" {
				t.Errorf("expected non-empty assetError, got empty")
			}
			if env.Data.Summary.Failed != 2 || len(env.Data.Results) != 1 {
				t.Errorf("data = %+v", env.Data)
			}
		})
	}
}
