// Package appsync watches process starts and exits through the kernel proc
// connector and tells which scenario the running apps call for.
package appsync

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"syscall"
)

// Kernel ABI (linux/connector.h, linux/cn_proc.h).
const (
	cnIdxProc         = 1
	cnValProc         = 1
	procCnMcastListen = 1
	procCnMcastIgnore = 2
	procEventExec     = 0x00000002
	procEventExit     = 0x80000000

	nlmsgHdrLen = 16
	cnMsgLen    = 20 // cb_id (8) + seq + ack + len (u16) + flags (u16)
)

// event is one exec or exit of a process (thread-group leader).
type event struct {
	isExec bool
	pid    int
}

// procConn is a NETLINK_CONNECTOR socket subscribed to proc events. It
// needs CAP_NET_ADMIN.
type procConn struct {
	fd             int
	hasEventFilter bool // the kernel takes an event mask (6.6+): no fork/uid/... events
}

func openProcConn() (*procConn, error) {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC, syscall.NETLINK_CONNECTOR)
	if err != nil {
		return nil, fmt.Errorf("netlink connector socket: %w", err)
	}
	if err := syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK, Groups: cnIdxProc}); err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("bind proc connector: %w", err)
	}
	// A receive timeout lets the reader notice that the context is done.
	timeout := syscall.Timeval{Sec: 1}
	if err := syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &timeout); err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("proc connector timeout: %w", err)
	}
	// Bursts of execs (a build, a shell loop) must not overflow the buffer.
	_ = syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_RCVBUF, 1<<20)
	connection := &procConn{fd: fd, hasEventFilter: isKernelAtLeast(6, 6)}
	if err := connection.control(procCnMcastListen); err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("proc connector listen: %w", err)
	}
	return connection, nil
}

func (pc *procConn) control(operation uint32) error {
	// struct proc_input {mcast_op, event_type} on 6.6+; before, only the op
	// (a longer message makes old kernels ignore the request).
	payloadLength := 4
	if pc.hasEventFilter {
		payloadLength = 8
	}
	message := make([]byte, nlmsgHdrLen+cnMsgLen+payloadLength)
	byteOrder := binary.LittleEndian
	byteOrder.PutUint32(message[0:], uint32(len(message)))   // nlmsg_len
	byteOrder.PutUint16(message[4:], syscall.NLMSG_DONE)     // nlmsg_type
	byteOrder.PutUint32(message[12:], uint32(os.Getpid()))   // nlmsg_pid
	byteOrder.PutUint32(message[16:], cnIdxProc)             // cb_id.idx
	byteOrder.PutUint32(message[20:], cnValProc)             // cb_id.val
	byteOrder.PutUint16(message[32:], uint16(payloadLength)) // len
	byteOrder.PutUint32(message[36:], operation)
	if pc.hasEventFilter {
		byteOrder.PutUint32(message[40:], procEventExec|procEventExit)
	}
	return syscall.Sendto(pc.fd, message, 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK})
}

// errOverrun means the socket buffer overflowed and events were lost.
var errOverrun = errors.New("proc connector: events lost")

// read waits up to the receive timeout for the next datagram and returns
// its exec/exit events (none on timeout).
func (pc *procConn) read(buffer []byte) ([]event, error) {
	length, _, err := syscall.Recvfrom(pc.fd, buffer, 0)
	if err != nil {
		switch err {
		case syscall.EAGAIN, syscall.EINTR:
			return nil, nil
		case syscall.ENOBUFS:
			return nil, errOverrun
		}
		return nil, err
	}
	return parse(buffer[:length]), nil
}

// parse decodes the netlink messages of one datagram.
func parse(datagram []byte) []event {
	byteOrder := binary.LittleEndian
	var events []event
	for len(datagram) >= nlmsgHdrLen {
		messageLength := int(byteOrder.Uint32(datagram[0:]))
		if messageLength < nlmsgHdrLen || messageLength > len(datagram) {
			break
		}
		msg := datagram[nlmsgHdrLen:messageLength]
		// proc_event: what (u32), cpu (u32), timestamp_ns (u64), then the
		// union: exec {pid, tgid}, exit {pid, tgid, code, signal, ...}.
		if len(msg) >= cnMsgLen+24 && byteOrder.Uint32(msg[0:]) == cnIdxProc {
			procEvent := msg[cnMsgLen:]
			what := byteOrder.Uint32(procEvent[0:])
			pid, tgid := int(byteOrder.Uint32(procEvent[16:])), int(byteOrder.Uint32(procEvent[20:]))
			if pid == tgid {
				switch what {
				case procEventExec:
					events = append(events, event{isExec: true, pid: pid})
				case procEventExit:
					events = append(events, event{isExec: false, pid: pid})
				}
			}
		}
		messageLength = (messageLength + 3) &^ 3 // NLMSG_ALIGN
		if messageLength >= len(datagram) {
			break
		}
		datagram = datagram[messageLength:]
	}
	return events
}

func (pc *procConn) close() {
	_ = pc.control(procCnMcastIgnore)
	syscall.Close(pc.fd)
}

// isKernelAtLeast compares the running kernel release with major.minor.
func isKernelAtLeast(major, minor int) bool {
	var utsname syscall.Utsname
	if syscall.Uname(&utsname) != nil {
		return false
	}
	var release []byte
	for _, char := range utsname.Release {
		if char == 0 {
			break
		}
		release = append(release, byte(char))
	}
	var runningMajor, runningMinor int
	if _, err := fmt.Sscanf(string(release), "%d.%d", &runningMajor, &runningMinor); err != nil {
		return false
	}
	return runningMajor > major || runningMajor == major && runningMinor >= minor
}
