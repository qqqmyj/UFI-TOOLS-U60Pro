package api

import "testing"

func TestRcLocalWithADB(t *testing.T) {
	base := "#!/bin/sh\nsh /data/ufi-tools/service.sh start\nexit 0\n"

	on := string(rcLocalWithADB([]byte(base), true))
	wantOn := "#!/bin/sh\nsh /data/ufi-tools/service.sh start\n" + adbAutostartLine + "\nexit 0\n"
	if on != wantOn {
		t.Fatalf("enable:\n got %q\nwant %q", on, wantOn)
	}
	on2 := string(rcLocalWithADB([]byte(on), true))
	if on2 != wantOn {
		t.Fatalf("enable idempotent:\n got %q\nwant %q", on2, wantOn)
	}
	off := string(rcLocalWithADB([]byte(on), false))
	if off != base {
		t.Fatalf("disable:\n got %q\nwant %q", off, base)
	}
	noExit := "#!/bin/sh\nfoo\n"
	got := string(rcLocalWithADB([]byte(noExit), true))
	want := "#!/bin/sh\nfoo\n" + adbAutostartLine + "\n"
	if got != want {
		t.Fatalf("no exit0:\n got %q\nwant %q", got, want)
	}
}
