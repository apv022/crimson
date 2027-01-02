package sandbox

import "syscall"

// The seccomp filter: which system calls a solver may not make. It is a small
// classic-BPF program that the kernel runs at every call; calls that are
// always allowed are answered from the kernel's own bitmap.

const canFilter = true

// What the filter answers.
const (
	retAllow  = 0x7fff0000
	retErrno  = 0x00050000
	retNotify = 0x7fc00000
)

// System calls by number; the syscall package lacks the newer ones.
const (
	nrOpen              = 2
	nrIoctl             = 16
	nrShmget            = 29
	nrSocket            = 41
	nrConnect           = 42
	nrSocketpair        = 53
	nrClone             = 56
	nrKill              = 62
	nrTruncate          = 76
	nrRename            = 82
	nrMkdir             = 83
	nrRmdir             = 84
	nrCreat             = 85
	nrLink              = 86
	nrUnlink            = 87
	nrSymlink           = 88
	nrChmod             = 90
	nrFchmod            = 91
	nrChown             = 92
	nrFchown            = 93
	nrLchown            = 94
	nrUtime             = 132
	nrMknod             = 133
	nrPtrace            = 101
	nrSetpriority       = 141
	nrSchedSetparam     = 142
	nrSchedSetscheduler = 144
	nrTkill             = 200
	nrSchedSetaffinity  = 203
	nrTgkill            = 234
	nrUtimes            = 235
	nrIoprioSet         = 251
	nrMigratePages      = 256
	nrOpenat            = 257
	nrMkdirat           = 258
	nrMknodat           = 259
	nrFchownat          = 260
	nrFutimesat         = 261
	nrUnlinkat          = 263
	nrRenameat          = 264
	nrLinkat            = 265
	nrSymlinkat         = 266
	nrFchmodat          = 268
	nrUnshare           = 272
	nrMovePages         = 279
	nrUtimensat         = 280
	nrPrlimit64         = 302
	nrSchedSetattr      = 314
	nrRenameat2         = 316
	nrSeccomp           = 317
	nrPidfdSendSignal   = 424
	nrPidfdOpen         = 434
	nrClone3            = 435
	nrOpenat2           = 437
	nrLandlockCreate    = 444
	nrLandlockAdd       = 445
	nrLandlockRestrict  = 446
	nrFchmodat2         = 452
)

const (
	cloneNew    = 0x7e020000 // every CLONE_NEW* flag that fits in clone's argument
	tmpfileFlag = 0x400000   // O_TMPFILE: a file without a name
	writeFlags  = syscall.O_WRONLY | syscall.O_RDWR | syscall.O_CREAT | syscall.O_TRUNC
)

// Refused under both kinds of isolation: a way out of it, a way into other
// processes or the kernel, or something only an administrator does.
var refused = []uint32{
	165, 166, 155, 161, // mount, umount2, pivot_root, chroot
	428, 429, 430, 431, 432, 433, 442, 467, // the newer mount calls
	321, 298, 323, // bpf, perf_event_open, userfaultfd
	425, 426, 427, // io_uring, whose requests no filter sees
	248, 249, 250, // add_key, request_key, keyctl
	246, 320, 175, 313, 176, // kexec and kernel modules
	308,                          // setns
	310, 311, 312, 438, 440, 448, // process_vm_*, kcmp, pidfd_getfd, process_madvise, process_mrelease
	303, 304, // file handles
	169, 167, 168, 170, 171, 163, 103, // reboot, swap, host names, acct, syslog
	164, 227, 159, 305, // clocks
	172, 173, 154, 153, // iopl, ioperm, modify_ldt, vhangup
	179, 443, 300, 134, 180, 212, // quotas, fanotify_init, uselib and dead calls
}

// Refused as well where no namespace keeps System V IPC and message queues apart.
var refusedIPC = []uint32{nrShmget, 30, 31, 64, 65, 66, 220, 68, 69, 70, 71, 240, 241}

var refusedIoctls = []uint32{
	0x5412, 0x541c, // TIOCSTI and TIOCLINUX type into a terminal
	0x40086602, 0x401c5820, 0x40806685, // change a file's attributes through a read-only descriptor
}

type insn struct {
	Code   uint16
	Jt, Jf uint8
	K      uint32
}

type filter []insn

func (f *filter) add(code uint16, jt, jf uint8, k uint32) { *f = append(*f, insn{code, jt, jf, k}) }
func (f *filter) load(off uint32)                         { f.add(0x20, 0, 0, off) }
func (f *filter) ret(v uint32)                            { f.add(0x06, 0, 0, v) }

// on appends a block for one system call. The block must end in a return.
func (f *filter) on(nr uint32, block func(b *filter)) {
	var b filter
	block(&b)
	f.add(0x15, 0, uint8(len(b)), nr) // too long a block would be a bug here; the self-test would show it
	*f = append(*f, b...)
}

func lo(arg int) uint32 { return uint32(16 + 8*arg) }

func errno(e syscall.Errno) uint32 { return retErrno | uint32(e) }

// rules is what the filter depends on.
type rules struct {
	Namespaces bool // bubblewrap keeps network, IPC and processes apart
	Network    bool
	Trace      bool // allow ptrace, which reaches the program's own processes only
	Signals    bool // the monitor also checks who gets a signal
	Changes    bool // the monitor carries out changes to files (see supervise)
	Truncate   bool // Landlock here does not know truncate
	UID, GID   uint32
}

func buildFilter(r rules) []insn {
	f := &filter{}
	f.load(4) // architecture: 32-bit calls have other numbers
	f.add(0x15, 1, 0, 0xc000003e)
	f.ret(errno(syscall.ENOSYS))
	f.load(0)
	f.add(0x35, 0, 1, 0x40000000) // the x32 calls
	f.ret(errno(syscall.ENOSYS))

	always := func(v uint32, list ...uint32) {
		for _, nr := range list {
			f.on(nr, func(b *filter) { b.ret(v) })
		}
	}
	flags := func(nr uint32, arg int, mask, v uint32) {
		f.on(nr, func(b *filter) {
			b.load(lo(arg))
			b.add(0x45, 0, 1, mask)
			b.ret(v)
			b.ret(retAllow)
		})
	}
	always(errno(syscall.EPERM), refused...)
	if !r.Trace {
		always(errno(syscall.EPERM), nrPtrace)
	}
	// Its arguments are in memory, where a filter cannot look; the C library
	// then uses clone.
	always(errno(syscall.ENOSYS), nrClone3)
	flags(nrClone, 0, cloneNew, errno(syscall.EPERM))
	flags(nrUnshare, 0, cloneNew|0x80, errno(syscall.EPERM))
	f.on(nrIoctl, func(b *filter) {
		b.load(lo(1))
		for _, c := range refusedIoctls {
			b.add(0x15, 0, 1, c)
			b.ret(errno(syscall.EPERM))
		}
		b.ret(retAllow)
	})
	f.on(nrSocket, func(b *filter) {
		allow := func(family uint32) {
			b.add(0x15, 0, 1, family)
			b.ret(retAllow)
		}
		b.load(lo(0))
		if r.Namespaces || r.Network {
			allow(syscall.AF_INET)
			allow(syscall.AF_INET6)
			allow(syscall.AF_NETLINK)
		}
		if r.Namespaces {
			allow(syscall.AF_UNIX)
		} else {
			// Unix sockets reach services outside (a desktop's, a container
			// manager's) by file name, so the monitor makes the connections.
			// Only kinds that must connect before they send are allowed.
			b.add(0x15, 1, 0, syscall.AF_UNIX)
			b.ret(errno(syscall.EPERM))
			b.load(lo(1))
			b.add(0x54, 0, 0, 0xf)
			b.add(0x15, 1, 0, syscall.SOCK_STREAM)
			allow(syscall.SOCK_SEQPACKET)
		}
		b.ret(errno(syscall.EPERM))
	})
	f.on(nrSocketpair, func(b *filter) {
		b.load(lo(0))
		b.add(0x15, 0, 1, syscall.AF_UNIX)
		b.ret(retAllow)
		b.ret(errno(syscall.EPERM))
	})
	if r.Namespaces {
		f.ret(retAllow)
		return *f
	}

	always(errno(syscall.EPERM), refusedIPC...)
	// Landlock leaves the owner and the attributes of files alone, so these
	// calls would reach any file of this user.
	always(errno(syscall.EOPNOTSUPP), 188, 189, 190, 197, 198, 199, 463, 466)
	same := func(nr uint32, arg int) { // keeping the owner is fine
		f.on(nr, func(b *filter) {
			b.load(lo(arg))
			b.add(0x15, 2, 0, 0xffffffff)
			b.add(0x15, 1, 0, r.UID)
			b.ret(errno(syscall.EPERM))
			b.load(lo(arg + 1))
			b.add(0x15, 2, 0, 0xffffffff)
			b.add(0x15, 1, 0, r.GID)
			b.ret(errno(syscall.EPERM))
			b.ret(retAllow)
		})
	}
	same(nrChown, 1)
	same(nrFchown, 1)
	same(nrLchown, 1)
	same(nrFchownat, 2)
	// The monitor answers what needs a look at the arguments; see supervise.
	always(retNotify, nrConnect)
	always(retNotify, nrChmod, nrFchmod, nrFchmodat, nrFchmodat2, nrUtime, nrUtimes, nrFutimesat, nrUtimensat)
	other := func(nr uint32, arg int) { // 0 is the caller itself
		f.on(nr, func(b *filter) {
			b.load(lo(arg))
			b.add(0x15, 0, 1, 0)
			b.ret(retAllow)
			b.ret(retNotify)
		})
	}
	for nr, arg := range otherProcess {
		other(nr, arg)
	}
	if !r.Signals {
		f.on(nrKill, func(b *filter) { // everyone, for which Landlock reports success without reaching them
			b.load(lo(0))
			b.add(0x15, 0, 1, 0xffffffff)
			b.ret(errno(syscall.EPERM))
			b.ret(retAllow)
		})
	} else {
		always(errno(syscall.EPERM), nrPidfdSendSignal)
		for nr, arg := range signalCalls {
			other(nr, arg)
		}
	}
	// O_NOFOLLOW is how the C library opens shared memory for reading.
	const opens = writeFlags | syscall.O_NOFOLLOW | tmpfileFlag
	flags(nrOpen, 1, opens, retNotify)
	flags(nrOpenat, 2, opens, retNotify)
	always(retNotify, nrCreat, nrLink, nrLinkat, nrUnlink, nrUnlinkat)
	if r.Changes {
		always(errno(syscall.ENOSYS), nrOpenat2)
		always(retNotify, nrTruncate, nrRename, nrRenameat, nrRenameat2, nrSymlink, nrSymlinkat, nrMkdir, nrMkdirat, nrRmdir, nrMknod, nrMknodat)
	} else if r.Truncate {
		always(errno(syscall.EACCES), nrTruncate)
	}
	f.ret(retAllow)
	return *f
}

// otherProcess are calls that change another process of the same user, which
// Landlock does not stop, and the argument that names it.
var otherProcess = map[uint32]int{nrPrlimit64: 0, nrSetpriority: 1, nrSchedSetparam: 0, nrSchedSetscheduler: 0,
	nrSchedSetaffinity: 0, nrSchedSetattr: 0, nrIoprioSet: 1, nrMigratePages: 0, nrMovePages: 0}

// signalCalls are checked by the monitor where Landlock has no signal scope.
var signalCalls = map[uint32]int{nrKill: 0, nrTkill: 0, nrTgkill: 0, 129: 0, 297: 0, nrPidfdOpen: 0}
