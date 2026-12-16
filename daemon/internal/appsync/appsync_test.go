package appsync

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"acerctl/daemon/internal/scenarios"
)

// datagram builds one netlink message carrying a proc_event.
func datagram(what uint32, pid, tgid int) []byte {
	message := make([]byte, nlmsgHdrLen+cnMsgLen+40)
	byteOrder := binary.LittleEndian
	byteOrder.PutUint32(message[0:], uint32(len(message)))
	byteOrder.PutUint32(message[16:], cnIdxProc)
	byteOrder.PutUint32(message[20:], cnValProc)
	procEvent := message[nlmsgHdrLen+cnMsgLen:]
	byteOrder.PutUint32(procEvent[0:], what)
	byteOrder.PutUint32(procEvent[16:], uint32(pid))
	byteOrder.PutUint32(procEvent[20:], uint32(tgid))
	return message
}

func TestParse(t *testing.T) {
	var datagrams []byte
	datagrams = append(datagrams, datagram(procEventExec, 100, 100)...)
	datagrams = append(datagrams, datagram(procEventExit, 101, 100)...) // a thread: ignored
	datagrams = append(datagrams, datagram(procEventExit, 100, 100)...)
	datagrams = append(datagrams, datagram(0x1, 102, 102)...) // fork: ignored
	got := parse(datagrams)
	want := []event{{isExec: true, pid: 100}, {isExec: false, pid: 100}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parse = %+v, want %+v", got, want)
	}
}

func TestTracker(t *testing.T) {
	var procTracker tracker
	procTracker.add(1, Match{"a", "x"})
	procTracker.add(2, Match{"b", "y"})
	if procTracker.top() != (Match{"b", "y"}) {
		t.Fatalf("top = %+v", procTracker.top())
	}
	procTracker.remove(2)
	if procTracker.top() != (Match{"a", "x"}) {
		t.Fatalf("top after exit = %+v", procTracker.top())
	}
	if procTracker.add(1, Match{"a", "x"}) {
		t.Fatal("re-adding pid 1 reported as new")
	}
	procTracker.remove(1)
	if procTracker.top() != (Match{}) {
		t.Fatalf("top when empty = %+v", procTracker.top())
	}
}

func fakeProc(t *testing.T, root string, pid, uid int, comm string, argv ...string) {
	dir := filepath.Join(root, strconv.Itoa(pid))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cmdline := ""
	for _, arg := range argv {
		cmdline += arg + "\x00"
	}
	os.WriteFile(filepath.Join(dir, "comm"), []byte(comm+"\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "cmdline"), []byte(cmdline), 0o644)
	os.WriteFile(filepath.Join(dir, "status"), []byte("Name:\t"+comm+"\nUid:\t"+strconv.Itoa(uid)+"\t"+strconv.Itoa(uid)+"\t0\t0\n"), 0o644)
}

func TestWatcherMatching(t *testing.T) {
	root := t.TempDir()
	seat := filepath.Join(root, "seat0")
	os.WriteFile(seat, []byte("IS_SEAT0=1\nACTIVE_UID=1000\n"), 0o644)
	store := scenarios.Load("")
	store.Put(scenarios.Scenario{Name: "game", Apps: []string{"eldenring.exe"}})
	store.Put(scenarios.Scenario{Name: "build", Apps: []string{"cc1plus"}})

	fakeProc(t, root, 10, 1000, "eldenring.exe", `Z:\games\ELDEN RING\Game\eldenring.exe`)
	fakeProc(t, root, 11, 1000, "wine64-preload", "/usr/lib/wine/wine64-preloader", `C:\x\EldenRing.exe`)
	fakeProc(t, root, 12, 0, "cc1plus", "/usr/libexec/gcc/cc1plus") // root: not the session user
	fakeProc(t, root, 13, 1000, "bash", "/bin/bash")

	watcher := &Watcher{ForApp: store.ForApp, procRoot: root, seatFile: seat, pending: make(chan Match, 1)}
	watcher.scan()
	if got := watcher.tracked.pids(); len(got) != 2 {
		t.Fatalf("tracked = %v, want pids 10 and 11", got)
	}
	if watcher.lastMatch != (Match{"game", "eldenring.exe"}) {
		t.Fatalf("match = %+v", watcher.lastMatch)
	}
	os.RemoveAll(filepath.Join(root, "10"))
	os.RemoveAll(filepath.Join(root, "11"))
	watcher.scan()
	if watcher.lastMatch != (Match{}) {
		t.Fatalf("match after exit = %+v", watcher.lastMatch)
	}
}

func TestMatchApp(t *testing.T) {
	for _, testCase := range []struct {
		app, name string
		want      bool
	}{
		{"eldenring.exe", "eldenring.exe", true},
		{"eldenring.exe", "EldenRing", true},
		{"eldenring", "eldenring.exe", true},
		{"cyberpunk2077.exe", "Cyberpunk2077.e", true}, // comm truncated to 15
		{"cyberpunk2077.exe", "cyberpunk", false},
		{"steam", "steamwebhelper", false},
	} {
		if got := scenarios.MatchApp(testCase.app, testCase.name); got != testCase.want {
			t.Errorf("MatchApp(%q, %q) = %v", testCase.app, testCase.name, got)
		}
	}
}
