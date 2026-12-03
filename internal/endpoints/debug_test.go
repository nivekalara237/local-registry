package endpoints_test

import (
	"bytes"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/nivekalara237/local-registry/internal/core"
	"github.com/nivekalara237/local-registry/internal/endpoints"
	"github.com/nivekalara237/local-registry/internal/storage"
	"github.com/nivekalara237/local-registry/internal/testutil"
)

func TestDebugTraceStaysOutOfAudit(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	root, reg := testutil.NewRegistry(t)
	bucket := storage.Debug(objectStore{storage.NewDisk(t.TempDir())}, "s3")
	reg.Layout = core.NewLayoutWith(root, bucket, bucket)
	auditLog, auditPath := testutil.TempAudit(t)
	reg.Audit = auditLog
	endpoints.AddUploadRoutes(reg, endpoints.UploadConfig{Token: testutil.TestToken})
	endpoints.AddReleaseRoutes(reg, "")
	h := reg.Mux

	testutil.PutAll(t, h, "v0.1.0", testutil.Release())
	testutil.PublishOK(t, h, "/gitlab/artifacts/v0.1.0/publish")
	testutil.Do(t, h, testutil.Call{Method: "GET", Target: "/gitlab/artifacts/v0.1.0/files/tool_0.1.0_linux_amd64.tar.gz"})

	out := logs.String()
	for _, want := range []string{
		`[client:==============================:disk] 100%`, "op=upload file=gitlab/v0.1.0/tool_0.1.0_linux_amd64.tar.gz",
		`[disk:==============================:s3] 100%`,
		`msg="upload lock acquired" op=upload target=gitlab/v0.1.0/`,
		`msg="upload staged" file=gitlab/v0.1.0/`,
		`msg="storage copy started" backend=s3 src=bin.local/.uploads-parts/`,
		`msg="upload lock acquired" op=publish target=gitlab/v0.1.0`,
		`msg="publish checked" product=gitlab version=v0.1.0`,
		`msg="promote started" mode=copy from=s3 to=s3`,
		`msg="publish done" product=gitlab version=v0.1.0`,
		`[s3:==============================:client] 100%`, "op=download file=gitlab/v0.1.0/tool_0.1.0_linux_amd64.tar.gz",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("debug output lacks %q", want)
		}
	}
	if strings.Contains(out, testutil.TestToken) {
		t.Fatal("the token is in the debug output")
	}
	raw, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "storage") || strings.Contains(string(raw), "[client:") || strings.Contains(string(raw), "lock") {
		t.Fatalf("debug output in the audit log:\n%s", raw)
	}
	for _, e := range testutil.ReadAudit(t, auditPath) {
		if e["event"] != "upload" && e["event"] != "publish" {
			t.Fatalf("unexpected audit event %v", e)
		}
	}
	if t.Failed() {
		t.Log(out)
	}
}
