/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2022 WireGuard LLC. All Rights Reserved.
 */

package ringlogger

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func writeThreads(path string) error {
	var wg sync.WaitGroup
	failures := make(chan error, 2)
	write := func(tag string, start, end int) {
		rl, err := NewRinglogger(path, tag)
		if err != nil {
			failures <- err
			return
		}
		defer rl.Close()
		for i := start; i < end; i++ {
			if _, err := fmt.Fprintf(rl, "bla bla bla %d", i); err != nil {
				failures <- err
				return
			}
		}
	}
	wg.Go(func() { write("ONE", 0, 1024) })
	wg.Go(func() { write("TWO", 1024, 2047) })
	wg.Wait()
	close(failures)
	return <-failures
}

func TestThreads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ringlogger_test.bin")
	rl, err := NewRinglogger(path, "READ")
	if err != nil {
		t.Fatal(err)
	}
	defer rl.Close()
	if err := writeThreads(path); err != nil {
		t.Fatal(err)
	}
	lines, _ := rl.FollowFromCursor(CursorAll)
	if len(lines) != 2047 {
		t.Fatalf("got %d lines, want 2047", len(lines))
	}
}

func TestLegacyLogLayout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.bin")
	rl, err := NewRinglogger(path, "TXT")
	if err != nil {
		t.Fatal(err)
	}
	defer rl.Close()
	if _, err := rl.WriteWithTimestamp([]byte("100%"), 123); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 8+2048*(8+512) || binary.LittleEndian.Uint32(data) != 0xbadbabe ||
		binary.LittleEndian.Uint32(data[4:]) != 1 || binary.LittleEndian.Uint64(data[8:]) != 123 ||
		string(data[16:27]) != "[TXT] 100%\x00" {
		t.Fatal("incompatible ring log layout")
	}
}

func TestThreadsOpenFailure(t *testing.T) {
	if err := writeThreads(filepath.Join(t.TempDir(), "missing", "log.bin")); err == nil {
		t.Fatal("expected an open error")
	}
}

func TestWriteText(t *testing.T) {
	if len(os.Args) != 3 {
		t.Fatal("Should pass exactly one argument")
	}
	rl, err := NewRinglogger("ringlogger_test.bin", "TXT")
	if err != nil {
		t.Fatal(err)
	}
	defer rl.Close()
	if _, err := fmt.Fprint(rl, os.Args[2]); err != nil {
		t.Fatal(err)
	}
}

func TestDump(t *testing.T) {
	rl, err := NewRinglogger("ringlogger_test.bin", "DMP")
	if err != nil {
		t.Fatal(err)
	}
	_, err = rl.WriteTo(os.Stdout)
	if err != nil {
		t.Fatal(err)
	}
	rl.Close()
}

func TestFollow(t *testing.T) {
	rl, err := NewRinglogger("ringlogger_test.bin", "FOL")
	if err != nil {
		t.Fatal(err)
	}
	cursor := CursorAll
	for {
		var lines []FollowLine
		lines, cursor = rl.FollowFromCursor(cursor)
		for _, line := range lines {
			fmt.Printf("%v: %s\n", line.Stamp, line.Line)
		}
		time.Sleep(300 * time.Millisecond)
	}
}
