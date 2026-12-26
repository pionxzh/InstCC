package main

import (
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestStartupEntry(t *testing.T) {
	// A scratch key, so the test never changes what the user's account starts.
	root := fmt.Sprintf(`Software\InstCC.Test.%d`, os.Getpid())
	s := startupEntry{run: root + `\Run`, approved: root + `\Approved`, name: "InstCC", command: `"C:\Tools 工具\InstCC.exe"`}
	t.Cleanup(func() {
		for _, key := range []string{s.run, s.approved, root} {
			registry.DeleteKey(registry.CURRENT_USER, key)
		}
	})
	expect := func(step string, want bool) {
		t.Helper()
		if got := s.enabled(); got != want {
			t.Fatalf("%s: enabled = %t, want %t", step, got, want)
		}
	}
	set := func(on bool) {
		t.Helper()
		if err := s.set(on); err != nil {
			t.Fatal(err)
		}
	}
	expect("no entry", false)
	set(false)
	set(true)
	expect("turned on", true)

	moved := s
	moved.command = `"D:\InstCC.exe"`
	if moved.enabled() {
		t.Fatal("entry for another path counted as enabled")
	}

	a, _, err := registry.CreateKey(registry.CURRENT_USER, s.approved, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for _, tc := range []struct {
		state byte
		want  bool
	}{{2, true}, {3, false}} {
		if err := a.SetBinaryValue(s.name, []byte{tc.state, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}); err != nil {
			t.Fatal(err)
		}
		expect(fmt.Sprintf("Task Manager state %d", tc.state), tc.want)
	}
	set(true)
	expect("turned on again after Task Manager", true)
	set(false)
	expect("turned off", false)
}
