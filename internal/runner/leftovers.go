package runner

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Background processes a task leaves behind are stopped when the task ends
// (docs/DESIGN.md section 7.4). The supervisor is a child subreaper, so orphaned
// descendants, including ones that called setsid or double-forked, are re-parented to
// it rather than to init and can be found by walking the process tree.

const prSetChildSubreaper = 36 // PR_SET_CHILD_SUBREAPER, linux/prctl.h

// becomeSubreaper makes orphaned descendants of this process its children.
func becomeSubreaper() error {
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, prSetChildSubreaper, 1, 0); errno != 0 {
		return errno
	}
	return nil
}

// procInfo is what /proc/<pid>/stat says about a process.
type procInfo struct {
	pid, ppid, pgrp int
	state           byte
	comm            string
}

func readProcs() []procInfo {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var out []procInfo
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue // gone meanwhile
		}
		s := string(b)
		open, closing := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
		if open < 0 || closing < open {
			continue
		}
		f := strings.Fields(s[closing+1:])
		if len(f) < 3 {
			continue
		}
		ppid, _ := strconv.Atoi(f[1])
		pgrp, _ := strconv.Atoi(f[2])
		out = append(out, procInfo{pid: pid, ppid: ppid, pgrp: pgrp, state: f[0][0], comm: s[open+1 : closing]})
	}
	return out
}

// leftovers returns the live processes that belong to the task: descendants of the
// supervisor (self) and members of the task's process group.
func leftovers(self, pgid int) []procInfo {
	procs := readProcs()
	children := map[int][]int{}
	byPID := map[int]procInfo{}
	for _, p := range procs {
		children[p.ppid] = append(children[p.ppid], p.pid)
		byPID[p.pid] = p
	}
	found := map[int]bool{}
	queue := []int{self}
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		for _, c := range children[pid] {
			if !found[c] {
				found[c] = true
				queue = append(queue, c)
			}
		}
	}
	for _, p := range procs {
		if pgid > 0 && p.pgrp == pgid {
			found[p.pid] = true
		}
	}
	var out []procInfo
	for pid := range found {
		if p := byPID[pid]; pid != self && p.state != 'Z' && p.state != 'X' {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b procInfo) int { return a.pid - b.pid })
	return out
}

// reapChildren collects exited children (adopted orphans) without blocking, and reports
// whether any children remain. It must only run after the task's own process has been
// waited for. A killed child stays a zombie until it is collected; if the supervisor
// exited first, the zombie would pass to init, and in a container whose PID 1 does not
// collect zombies it would stay there.
func reapChildren() (remaining bool) {
	for {
		var ws syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &ws, syscall.WNOHANG, nil)
		switch {
		case pid > 0:
			continue // collected one; look for more
		case errors.Is(err, syscall.EINTR):
			continue
		case pid == 0:
			return true // children that have not exited (yet)
		default:
			return false // ECHILD: no children left
		}
	}
}

func describe(ps []procInfo) string {
	const max = 10
	var parts []string
	for i, p := range ps {
		if i == max {
			parts = append(parts, fmt.Sprintf("and %d more", len(ps)-max))
			break
		}
		parts = append(parts, fmt.Sprintf("%d (%s)", p.pid, p.comm))
	}
	return strings.Join(parts, ", ")
}

// stopLeftovers stops the processes the task left running: SIGTERM, then SIGKILL after
// grace. It returns once they are gone, or after a last short wait following SIGKILL.
func stopLeftovers(con *console, self, pgid int, grace time.Duration) {
	reapChildren()
	left := leftovers(self, pgid)
	if len(left) == 0 {
		return
	}
	con.notef("the task left %d background processes running: %s; stopping them", len(left), describe(left))
	signalAll := func(sig syscall.Signal) {
		if pgid > 0 {
			_ = syscall.Kill(-pgid, sig)
		}
		for _, p := range leftovers(self, pgid) {
			_ = syscall.Kill(p.pid, sig)
		}
	}
	// waitGone polls until no leftovers remain (re-scanning, as a dying process's
	// children are re-parented to us) and all of them have been collected, or the
	// deadline passes.
	waitGone := func(d time.Duration) bool {
		deadline := time.Now().Add(d)
		for {
			if !reapChildren() && len(leftovers(self, pgid)) == 0 {
				return true
			}
			if time.Now().After(deadline) {
				return false
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	signalAll(syscall.SIGTERM)
	if waitGone(grace) {
		return
	}
	left = leftovers(self, pgid)
	con.notef("%d background processes did not stop within %s; killing them: %s", len(left), grace, describe(left))
	for range 3 { // a process may fork between the scan and the signal
		signalAll(syscall.SIGKILL)
		if waitGone(time.Second) {
			return
		}
	}
	con.notef("could not stop: %s", describe(leftovers(self, pgid)))
}
