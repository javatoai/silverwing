package supervision

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestReviewerCredentialGuardIsReadOnly(t *testing.T) {
	credentialPath := filepath.Join(t.TempDir(), "synthetic-account.yml")
	if err := os.WriteFile(credentialPath, []byte("synthetic fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	guard, err := protectReviewerCredentials(credentialPath)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(guard)

	reader, err := os.Open(credentialPath)
	if err != nil {
		t.Fatalf("credential provider could not open the guarded fixture: %v", err)
	}
	reader.Close()
	if writer, err := os.OpenFile(credentialPath, os.O_WRONLY, 0o600); err == nil {
		writer.Close()
		t.Error("the credential guard allowed writing")
	}
	if err := os.Remove(credentialPath); err == nil {
		t.Error("the credential guard allowed deleting")
	}
}

func TestReviewerHarnessOutputIsBounded(t *testing.T) {
	var output reviewerOutput
	const size = reviewerResponseLimit * 2
	got, err := io.Copy(&output, io.LimitReader(strings.NewReader(strings.Repeat("x", size)), size))
	if err != nil || got != size || output.buffer.Len() > reviewerResponseLimit || !output.overflow {
		t.Fatalf("output limit not enforced: wrote=%d kept=%d overflow=%v err=%v", got, output.buffer.Len(), output.overflow, err)
	}
}
