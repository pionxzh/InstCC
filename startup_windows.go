package main

import (
	"errors"
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// startupEntry is a per-user program that Windows starts at sign-in.
type startupEntry struct {
	run      string // Key whose values are the commands to start.
	approved string // Key where Task Manager records entries the user turned off.
	name     string
	command  string
}

func newStartupEntry() (startupEntry, error) {
	exe, err := os.Executable()
	if err != nil {
		return startupEntry{}, err
	}
	const base = `Software\Microsoft\Windows\CurrentVersion\`
	return startupEntry{
		run:      base + `Run`,
		approved: base + `Explorer\StartupApproved\Run`,
		name:     "InstCC",
		command:  `"` + exe + `"`,
	}, nil
}

// enabled reports whether Windows will start this copy of the program. An
// entry for another path, or one turned off in Task Manager, doesn't count.
func (s startupEntry) enabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, s.run, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	command, _, err := k.GetStringValue(s.name)
	if err != nil || !strings.EqualFold(command, s.command) {
		return false
	}
	a, err := registry.OpenKey(registry.CURRENT_USER, s.approved, registry.QUERY_VALUE)
	if err != nil {
		return true
	}
	defer a.Close()
	// An odd first byte means turned off. No value means never changed.
	state, _, err := a.GetBinaryValue(s.name)
	return err != nil || len(state) == 0 || state[0]&1 == 0
}

func (s startupEntry) set(on bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, s.run, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if on {
		err = k.SetStringValue(s.name, s.command)
	} else {
		err = ignoreMissing(k.DeleteValue(s.name))
	}
	if err != nil {
		return err
	}
	// Drop Task Manager's record so that it can't override this choice.
	a, err := registry.OpenKey(registry.CURRENT_USER, s.approved, registry.SET_VALUE)
	if err != nil {
		return ignoreMissing(err)
	}
	defer a.Close()
	return ignoreMissing(a.DeleteValue(s.name))
}

func ignoreMissing(err error) error {
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}
