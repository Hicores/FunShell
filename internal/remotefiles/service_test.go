package remotefiles

import (
	"context"
	"strings"
	"testing"

	"funshell/internal/sshclient"
)

func TestPathsAndArchiveValidationBeforeIO(t *testing.T) {
	s := Service{}
	for _, p := range []string{"relative", "/bad\x00name", "/bad\nname"} {
		if ValidatePath(p) == nil {
			t.Fatal("invalid path accepted")
		}
	}
	if _, err := s.CreateArchive(context.Background(), "unused", "/", "/a.tar.gz"); err == nil {
		t.Fatal("root archived")
	}
	if _, err := s.CreateArchive(context.Background(), "unused", "/srv/app", "/other/app.tar.gz"); err == nil {
		t.Fatal("archive stored outside source parent")
	}
	if _, err := s.ExtractArchive(context.Background(), "unused", "/srv/a.zip", "/tmp"); err == nil {
		t.Fatal("unsupported archive format accepted")
	}
	if Quote("it's a path") != "'it'\\''s a path'" {
		t.Fatal("shell quote changed")
	}
}
func TestCommandResultAcceptsExactMarkerAndPreservesFailureDetails(t *testing.T) {
	zero, one := 0, 1
	if CheckResult("test", sshclient.ExecResult{Stdout: success + "\n"}) != nil || CheckResult("test", sshclient.ExecResult{ExitStatus: &zero}) != nil {
		t.Fatal("success rejected")
	}
	for _, r := range []sshclient.ExecResult{{Stdout: "prefix" + success}, {Stdout: "permission denied", ExitStatus: &one}, {ExitStatus: &one}, {}} {
		if err := CheckResult("action", r); err == nil || !strings.Contains(err.Error(), "action") {
			t.Fatal("failure hidden")
		}
	}
}
