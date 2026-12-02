package main

import (
	"context"
	"io"
	"testing"

	"libs/go/blazebot/levels"
)

func TestParseImportArgs(t *testing.T) {
	got, err := parseImportArgs([]string{"--source-guild", "42", "--target-guild", "43", "--dry-run"})
	if err != nil || got != (levels.ImportRequest{Source: "42", Target: "43", DryRun: true}) {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err = parseImportArgs([]string{"-source-guild=42", "-target-guild=43"}); err != nil || got.DryRun {
		t.Fatalf("%+v %v", got, err)
	}
	for _, args := range [][]string{
		{},
		{"--source-guild", "42"},
		{"--target-guild", "43"},
		{"--source-guild", "42", "--target-guild", "<test guild>"},
		{"--source-guild", "../42", "--target-guild", "43"},
		{"--source-guild", "42", "--target-guild", "43", "--force"},
		{"--source-guild", "42", "--target-guild", "43", "dry-run"},
	} {
		// A mistyped flag must never fall through to a real import.
		if got, err := parseImportArgs(args); err == nil {
			t.Errorf("%q accepted as %+v", args, got)
		}
	}
}

func TestImportRefusesBadArgumentsBeforeConnecting(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	if err := runImport(context.Background(), []string{"--dry-run"}, io.Discard); err == nil {
		t.Fatal("expected a usage error")
	}
}
