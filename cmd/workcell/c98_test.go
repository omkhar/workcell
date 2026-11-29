// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

// Candidate C98 (I12, R6): the walk judges .git a regular file by fstatat, then opens and reads it with no fstat of the descriptor. A FIFO that a writer holds and never writes to, traded for the gitfile under the name .git between the two, parks write's read, so `workcell pull` and `workcell diff` hang with their session lock. Fails until the fix lands.

//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestC98IsGitFIFOReturns(t *testing.T) {
	t.Run("control", func(t *testing.T) { c98(t, false) })  // .git stays the gitfile: the same walk ends
	t.Run("exchanged", func(t *testing.T) { c98(t, true) }) // the FIFO and the gitfile trade the name .git throughout
}

func c98(t *testing.T, swap bool) {
	dir := t.TempDir()
	must(0, os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: nowhere\n"), 0o644))
	must(0, unix.Mkfifo(filepath.Join(dir, "f"), 0o644))
	r := must(unix.Open(filepath.Join(dir, "f"), unix.O_RDONLY|unix.O_NONBLOCK, 0)) // lets the writer's open return at once
	w := must(unix.Open(filepath.Join(dir, "f"), unix.O_WRONLY, 0))                 // held for the walk, writing nothing
	unix.Close(r)
	m, root := &manifest{limit: 1 << 30}, openDir(t, dir)
	for i := range 4000 { // many entries, so the write runs long while the names trade
		must(0, m.add(fileEntry("e"+strconv.Itoa(i), 0, false)))
	}
	stop, swapped := make(chan struct{}), sync.WaitGroup{}
	if swap {
		swapped.Go(func() { // the guest's RENAME frames, as fast as the host allows
			for {
				select {
				case <-stop:
					return
				default:
					unix.Renameat2(root, ".git", root, "f", unix.RENAME_EXCHANGE)
				}
			}
		})
	}
	done := make(chan error, 1)
	go func() { done <- write(root, m, from(nil)) }()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Errorf("write is still parked 5s into a walk of %d entries while a held FIFO traded names with the gitfile .git: workcell pull hangs (I12)", len(m.entries))
		defer func() { <-done }() // after the writer's end of the FIFO is closed, which ends the parked read, so nothing is left behind
	}
	close(stop)
	swapped.Wait()
	unix.Close(w)
}
