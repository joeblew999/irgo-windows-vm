package utmvm

// One command, from a fresh clone to a Windows VM that answers.
//
// Everything this project does was already possible as eight or nine separate
// calls, in an order you had to know, with waits between them that are not
// obvious and a UTM restart in the middle that is not discoverable at all. That
// is a tool for the person who wrote it.
//
// VMCreate is the same work as one idempotent step. Every stage asks whether it is
// already done and skips if so, which means:
//
//   - running it twice is safe, and the second run is seconds rather than an hour;
//   - an interrupted run is resumed by running it again, not restarted;
//   - it is the same command whether you have nothing, an ISO, or a half-built VM.
//
// Idempotency here is not a nicety. The expensive stages are a 4.2 GB download
// and a 45-minute unattended install, and a setup command that redoes either
// because something later failed is one nobody will run twice.

import (
	"context"
	"crypto/rand"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// VMCreateOptions configures VMCreate.
type VMCreateOptions struct {
	VMName  string
	ISO     string // media to use; empty means "find or build one"
	Timeout time.Duration

	// Install drives the unattended Windows installation, which takes about 45
	// minutes. Off by default for the same reason.
	Install bool

	// NoGolden installs from the ISO even when a golden image exists — which
	// is how the VM a new golden image is sealed from gets made.
	NoGolden bool

	// OS is the system to make: GuestWindows, which empty also means, or
	// GuestLinux. For a VM that exists it is the system its record says.
	OS string
}

// VMCreateStage is one step, and what happened to it.
type VMCreateStage struct {
	Name    string
	Skipped bool // already satisfied
	Detail  string
	Err     error
}

// VMCreateResult is the whole run.
type VMCreateResult struct {
	Stages []VMCreateStage
	ISO    string
	VM     string
	Ready  bool // the guest agent answered
}

// VMCreate takes a machine from wherever it is to a Windows VM that answers.
//
// It returns the stages it went through, including the ones it skipped, because
// "nothing to do" is the most valuable thing an idempotent command can tell you
// and is indistinguishable from "did nothing" unless it says so.
func VMCreate(opts VMCreateOptions, log func(string)) (VMCreateResult, error) {
	var res VMCreateResult
	// No timestamp here: the caller's printer owns that, and adding one too
	// produced "[   0.2s] [   0.2s]".
	say := func(f string, a ...any) {
		if log != nil {
			log(fmt.Sprintf(f, a...))
		}
	}
	last := time.Now()
	step := 0
	steps := 7 // 2 for a clone of the golden image
	if opts.OS == GuestLinux {
		steps = 6 // 4 for a VM that exists (linux_vm.go)
	}

	// bootWait is how long an already-installed VM gets to answer before
	// vm-create gives up and says so. Two minutes, not ten: booting Windows
	// takes under one, and anything longer is Update, which no amount of
	// waiting inside this command improves — re-running is cheap and the
	// screenshot says what it is doing.
	const bootWait = 2 * time.Minute
	begin := func(name string) {
		step++
		say("STEP %d/%d  %s", step, steps, name)
	}
	stage := func(name string, skipped bool, detail string, err error) error {
		took := time.Since(last)
		last = time.Now()
		if took > 200*time.Millisecond {
			detail = fmt.Sprintf("%s  [%s]", detail, took.Round(time.Millisecond))
		}
		res.Stages = append(res.Stages, VMCreateStage{name, skipped, detail, err})
		switch {
		case err != nil:
			say("          ✗ %s", err)
		case skipped:
			say("          already done (%s)", detail)
		default:
			say("          %s", detail)
		}
		return err
	}

	if opts.VMName == "" {
		opts.VMName = DefaultVMName
	}
	if opts.Timeout == 0 {
		opts.Timeout = 60 * time.Minute
	}
	res.VM = opts.VMName

	// 1. The hypervisor. Nothing else can be checked without it.
	begin("UTM")
	in, err := EnsureUTM()
	if err != nil {
		return res, stage("UTM", false, "", err)
	}
	if err := stage("UTM", true, in.Version+" at "+in.Path, nil); err != nil {
		return res, err
	}

	// A Linux VM shares that step and nothing after it: no installer, no
	// guest tools CD, no boot to drive (linux_vm.go).
	if opts.OS == GuestLinux {
		return res, vmCreateLinux(opts, &res, &steps, begin, stage, say)
	}

	// A new VM comes from the golden image when there is one: a clone in
	// seconds and a boot, instead of Setup for 45 minutes and a UTM restart
	// that stops every other VM. No media, no guest-tools download, no bundle
	// written by this process. When there is none it says so and installs,
	// rather than silently taking the 45 minutes.
	if _, fErr := Find(opts.VMName); errors.Is(fErr, ErrNoVM) {
		if opts.NoGolden {
			say("          -golden=false: installing from the ISO, whether or not there is a golden image")
		} else if _, ok, gErr := goldenEntry(windowsGuest); gErr != nil {
			return res, stage("the golden image", false, "", gErr)
		} else if ok {
			steps = 2
			begin("a clone of the golden image, " + GoldenVMName)
			if _, cErr := CloneFromGolden(opts.VMName, GuestWindows, say); cErr != nil {
				return res, stage("clone the golden image", false, "", cErr)
			}
			res.Ready = true
			_ = stage("clone the golden image", false, "cloned, booted, agent answering", nil)
			return res, nil
		} else {
			switch r, cached, cErr := GoldenCacheFromEnv(); {
			case cErr != nil:
				return res, stage("the golden image", false, "", fmt.Errorf(
					"%w\n  vm-create -golden=false installs from the ISO instead", cErr))
			case cached && opts.Install:
				steps = 3
				begin("the golden image, from your private cache")
				say("          no golden image here; pulling it from %s instead of installing Windows", r.Where())
				if pErr := importer.pullGolden(context.Background(), r, say); pErr != nil {
					return res, stage("pull the golden image", false, "", pErr)
				}
				_ = stage("pull the golden image", false, "pulled and imported as "+GoldenVMName, nil)
				begin("a clone of the golden image, " + GoldenVMName)
				if _, cErr := CloneFromGolden(opts.VMName, GuestWindows, say); cErr != nil {
					return res, stage("clone the golden image", false, "", cErr)
				}
				res.Ready = true
				_ = stage("clone the golden image", false, "cloned, booted, agent answering", nil)
				return res, nil
			case cached:
				// Stopped here rather than going on to write a bundle: a VM
				// that exists is never cloned, so the next -install would
				// install after all.
				say("          no golden image here, and your private cache is configured (%s).", r.Where())
				say("          re-run with -install to pull it (minutes) and clone it, instead of installing Windows")
				return res, nil
			default:
				say("          no golden image (%s) — falling back to a full install from the ISO.", GoldenVMName)
				say("          To make every later VM take seconds instead: install one under a throwaway")
				say("          name (vm-create -vm g1 -install), then vm-golden-create -vm g1. Or set")
				say("          UTM_VM_GOLDEN_URL and UTM_VM_GOLDEN_TOKEN to pull one from your private cache.")
			}
		}
	}

	// 2. The guest tools. Skipped VMs boot fine and are then unreachable —
	// no network, no exec, no IP — so this is checked before anything is built.
	begin("the guest tools")
	hadTools := true
	if _, tErr := GuestToolsISO(); tErr != nil {
		hadTools = false
		say("… downloading UTM guest tools (~120 MB)")
	}
	gt, gErr := EnsureGuestTools()
	if gErr != nil {
		return res, stage("guest tools", false, "", gErr)
	}
	if err := stage("guest tools", hadTools, filepath.Base(gt), nil); err != nil {
		return res, err
	}

	// 3. ISOGet. Three ways to already have it, in order of preference, then
	// building one.
	begin("the Windows media")
	iso := isoBuiltPath()
	if _, sErr := os.Stat(iso); sErr != nil {
		iso = isoPath()
	}
	if _, sErr := os.Stat(iso); sErr != nil {
		return res, stage("the Windows media", false, "", fmt.Errorf(
			"no media at %s\n  AppCreate `utm-vm iso-create` first", Home(ISODir())))
	}
	_ = stage("the Windows media", true, filepath.Base(iso), nil)
	res.ISO = iso

	// 4. Protect it. Free, and the difference between a slip and a 4.2 GB
	// re-download of something rate-limited.
	begin("protecting the media")
	if st, sErr := isoLinks(iso, nil); sErr == nil && st.Protected {
		_ = stage("protect the media", true, "immutable", nil)
	} else if pErr := isoProtect(iso); pErr != nil {
		// Not fatal: an unprotected ISO still works, it is just easier to lose.
		_ = stage("protect the media", false, "could not: "+pErr.Error(), nil)
	} else {
		_ = stage("protect the media", false, "now immutable", nil)
	}

	// 5. Permission to drive UTM, asked before anything expensive.
	//
	// This is the one prerequisite that cannot be installed: it is a consent
	// dialog. Asked here rather than at boot time so a missing grant costs a
	// second instead of forty minutes of install followed by a timeout that
	// says nothing about permissions.
	begin("permission to drive UTM")
	if aErr := CheckAutomation(); aErr != nil {
		return res, stage("control UTM", false, "", aErr)
	}
	_ = stage("control UTM", true, "permitted", nil)

	// 6. The VM bundle.
	begin("the VM bundle")
	existing, findErr := Find(opts.VMName)
	if findErr == nil {
		_ = stage("VM bundle", true, opts.VMName+" ("+existing.Status+")", nil)
	} else {
		// Written outside UTM's folder and imported by UTM, under the machine
		// lock: the media is read while the bundle is made, and iso-delete
		// must not take it away underneath. Seconds, so no other VM's work
		// waits on it for long.
		//
		// This step used to write into UTM's folder and then restart UTM so it
		// rescanned — the step nobody discovers alone. The write is refused to
		// a process without access to other apps' data, and the restart
		// stopped every running VM.
		release, lErr := Acquire(MachineLock)
		if lErr != nil {
			return res, stage("VM bundle", false, "", lErr)
		}
		staged := filepath.Join(stagingDir(), opts.VMName+bundleExt)
		removeStaged(staged) // left by a run that died between writing and importing
		say("… writing it to %s", Home(staged))
		_, cErr := Create(Options{
			Name:       opts.VMName,
			InstallISO: iso,
			OutDir:     stagingDir(),
		})
		if cErr == nil {
			say("… having UTM import it")
			cErr = registerBundle(staged, opts.VMName)
		}
		release()
		if cErr != nil {
			return res, stage("VM bundle", false, "", cErr)
		}
		_ = stage("VM bundle", false, "created and registered "+opts.VMName+", no UTM restart", nil)
	}

	// 6. Is it already installed and answering?
	vm := Named(opts.VMName)
	if vm.AgentReady() {
		res.Ready = true
		_ = stage("Windows", true, "installed, agent answering", nil)
		return res, nil
	}

	// Suspended is the cheap case and must be checked before anything decides
	// this VM needs booting. Resuming restores RAM and never reaches firmware:
	// seconds, no keystrokes, and it works with the Mac's screen locked —
	// where a cold boot cannot, because UTM routes the keystrokes that drive
	// the UEFI shell through a display window.
	if vm.IsPaused() {
		say("… resuming from suspend")
		if rErr := vm.Resume(); rErr != nil {
			return res, stage("resume", false, "", rErr)
		}
		if vm.waitForAgentEvery(2*time.Minute, time.Second) == nil {
			res.Ready = true
			_ = stage("resume", false, "restored from suspend, agent answering", nil)
			return res, nil
		}
		_ = stage("resume", false, "resumed, but the agent has not answered yet", nil)
	}

	// Installed but off is the other cheap case, and it was missing: this said
	// "not installed yet — re-run with -install", which is false and invites a
	// 45-minute reinstall over working Windows. Booting is a minute or two.
	if e, fErr := Find(opts.VMName); fErr == nil {
		if bundle, bErr := BundlePath(e.Name); bErr == nil {
			if p := Inspect(e.UUID, bundle); p.BootEntryWritten {
				begin("booting the Windows already on it")
				if rErr := EnsureReady(e.UUID, bundle, bootWait, say); rErr != nil {
					return res, stage("boot Windows", false, "", rErr)
				}
				res.Ready = true
				_ = stage("boot Windows", false, "booted, agent answering", nil)
				return res, nil
			}
		}
	}

	if !opts.Install {
		_ = stage("Windows", false, "not installed yet — re-run with -install (about 45 minutes)", nil)
		return res, nil
	}

	// 7. The long one.
	//
	// RunInstall, not EnsureReady. They are not interchangeable and using the
	// wrong one is a silent failure: EnsureReady RECOVERS a VM that has Windows
	// on it already, while an install has TWO boot phases — Setup copies files,
	// reboots, and lands back in the UEFI shell needing a different boot, off
	// the ESP this time. EnsureReady does not know about the second phase, so a
	// fresh VM would sit at a shell prompt until the timeout.
	begin("installing Windows unattended — about 45 minutes")
	e, fErr := Find(opts.VMName)
	if fErr != nil {
		return res, stage("install Windows", false, "", fErr)
	}
	bundle, dErr := BundlePath(e.Name)
	if dErr != nil {
		return res, stage("install Windows", false, "", dErr)
	}

	// An installed VM that is merely off needs recovering, not reinstalling —
	// and reinstalling would destroy it. The boot entry Setup registers is what
	// distinguishes the two, and it is a GUESS: a partially installed disk
	// satisfies it too. So this boots and waits for the agent rather than
	// announcing an install that may not have finished, and the timeout is the
	// answer when it did not.
	if Inspect(e.UUID, bundle).BootEntryWritten {
		say("          it looks installed — booting to find out")
		if rErr := EnsureReady(e.UUID, bundle, opts.Timeout, say); rErr != nil {
			return res, stage("boot Windows", false, "", rErr)
		}
		res.Ready = true
		_ = stage("boot Windows", false, "booted, agent answering", nil)
		return res, nil
	}

	if iErr := RunInstall(InstallOptions{
		VMRef:      e.UUID,
		BundlePath: bundle,
		Media:      iso,
		Timeout:    opts.Timeout,
		Log:        Out,
	}); iErr != nil {
		return res, stage("install Windows", false, "", iErr)
	}
	res.Ready = true
	_ = stage("install Windows", false, "installed and answering", nil)
	return res, nil
}

// ---- making a bundle, and driving the install ----

// Options controls bundle creation.
type Options struct {
	Name         string // VM name; also the bundle filename
	InstallISO   string // path to the Windows ARM64 ISO
	UnattendISO  string // prebuilt answer-file medium; leave empty to generate one
	NoGuestTools bool   // skip the guest tools CD (utmctl exec will not work)
	OutDir       string // parent directory; defaults to DefaultVMDir()
	DiskGiB      int    // system disk size, sparse
	MemoryMiB    int
	CPUCount     int

	// NoGPUAccel drops host GPU acceleration. See the display comment in
	// config.go: it removes one of the two devices that block a durable
	// suspend, and does not on its own make one possible.
	NoGPUAccel bool
}

func (o *Options) setDefaults() {
	if o.DiskGiB == 0 {
		o.DiskGiB = 64
	}
	if o.MemoryMiB == 0 {
		o.MemoryMiB = vmMemoryMiB
	}
	if o.CPUCount == 0 {
		o.CPUCount = 4
	}
	if o.Name == "" {
		o.Name = "Win11ARM"
	}
}

// Create writes a bootable UTM bundle and returns its path.
//
// The install ISO is hardlinked rather than copied. Both the source and UTM's
// container live on the same APFS volume in every normal setup, so a 5 GB image
// costs nothing to reference. Creation falls back to a copy across volumes.
func Create(opts Options) (string, error) {
	opts.setDefaults()

	if _, err := os.Stat(opts.InstallISO); err != nil {
		return "", fmt.Errorf("install ISO: %w", err)
	}
	if opts.OutDir == "" {
		d, err := DefaultVMDir()
		if err != nil {
			return "", err
		}
		opts.OutDir = d
	}

	// Check space before writing anything. The sparse disk and hardlinked ISO
	// make a new bundle look nearly free, so the real cost only shows up
	// mid-install — where running out corrupts the VM and wastes 20 minutes.
	if sp, err := CheckSpace(opts.OutDir, opts.InstallISO); err == nil && !sp.OK {
		return "", fmt.Errorf("not enough disk space: %s.\n"+
			"Windows Setup would fail partway and leave an unusable VM", sp)
	}

	bundle := filepath.Join(opts.OutDir, opts.Name+bundleExt)
	if _, err := os.Stat(bundle); err == nil {
		return "", fmt.Errorf("%s already exists; remove it or choose another name", bundle)
	}
	data := filepath.Join(bundle, bundleData)
	if err := os.MkdirAll(data, 0o755); err != nil {
		return "", err
	}
	// Anything below this point that fails leaves a half-built bundle, which
	// UTM would try to load and reject confusingly. Clean up instead.
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(bundle) // cleanup of a failed create; the create error is the news
		}
	}()

	if err := createSparse(filepath.Join(data, diskImage), int64(opts.DiskGiB)<<30); err != nil {
		return "", fmt.Errorf("system disk: %w", err)
	}
	if err := cloneOrCopy(opts.InstallISO, filepath.Join(data, installISO)); err != nil {
		return "", fmt.Errorf("install ISO: %w", err)
	}

	cfg := Config{
		Name:       opts.Name,
		UUID:       newUUID(),
		MemoryMiB:  opts.MemoryMiB,
		CPUCount:   opts.CPUCount,
		MACAddress: randomMAC(),
		NoGPUAccel: opts.NoGPUAccel,
	}

	// Never empty: an empty Identifier renders a plist UTM rejects with the
	// generic "cannot import this VM" that names no field (see config.go). That
	// was once guarded by checking newUUID's error; it has none now, because
	// crypto/rand.Read cannot fail (see newUUID).
	cfg.Drives = append(cfg.Drives,
		Drive{ID: newUUID(), ImageName: diskImage, Type: DriveDisk, Interface: windowsGuest.diskIface},
		Drive{ID: newUUID(), ImageName: installISO, Type: DriveCD, Interface: IfaceUSB, ReadOnly: true},
	)

	// The unattend medium is generated unless the caller supplied one. This is
	// what carries autounattend.xml, startup.nsh and the probe binaries.
	unattendImg := filepath.Join(data, unattendISO)
	if opts.UnattendISO != "" {
		if err := cloneOrCopy(opts.UnattendISO, unattendImg); err != nil {
			return "", fmt.Errorf("unattend medium: %w", err)
		}
	} else {
		if err := BuildPayload(unattendImg, PayloadOptions{}); err != nil {
			return "", fmt.Errorf("building unattend medium: %w", err)
		}
	}
	// A CD, not a removable disk. Attached as a FAT disk, Setup ignored
	// autounattend.xml and ran interactively with no diagnostic; as a CD it is
	// read and applied. Do not "improve" this back to a disk.
	cfg.Drives = append(cfg.Drives,
		Drive{ID: newUUID(), ImageName: unattendISO, Type: DriveCD, Interface: IfaceUSB, ReadOnly: true})

	// Guest tools give the QEMU guest agent, and with it utmctl exec and
	// ip-address. A VM without them boots but cannot be driven from the host,
	// which defeats the purpose of generating one from code — so this is on by
	// default and its absence is reported, not silently skipped.
	if !opts.NoGuestTools {
		gt, err := GuestToolsISO()
		if err != nil {
			return "", err
		}
		if err := cloneOrCopy(gt, filepath.Join(data, guestISO)); err != nil {
			return "", fmt.Errorf("guest tools: %w", err)
		}
		cfg.Drives = append(cfg.Drives,
			Drive{ID: newUUID(), ImageName: guestISO, Type: DriveCD, Interface: IfaceUSB, ReadOnly: true})
	}

	plist, err := cfg.Plist()
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(bundle, "config.plist"), []byte(plist), 0o644); err != nil {
		return "", err
	}

	ok = true
	return bundle, nil
}

// createSparse makes a file of the given logical size without writing blocks.
// APFS, ext4 and NTFS all keep this sparse, so a 64 GiB disk costs kilobytes
// until the guest writes to it.
func createSparse(path string, size int64) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	// Close checked: this creates the VM's 64 GB system disk, and a close
	// error here is a disk that looks made and is not.
	if err := f.Truncate(size); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// cloneOrCopy puts a copy of src at dst: an APFS clone where it can be, which
// shares every block and costs nothing, and a real copy where it cannot. The
// copy never carries the immutable flag.
//
// It was linkOrCopy, a hardlink. Two findings made that wrong:
//
//   - The media is protected, and `ln` to an immutable file is EPERM, so the
//     flag had to be lifted for the link; and a link shares the inode, flag
//     included. UTM now imports the staged bundle by cloning it (copyfile
//     copies BSD flags — measured), and later deletes the ISO when the medium
//     is ejected, which an immutable file refuses. A clone is its own inode,
//     and its flag is cleared here.
//   - The link never survived anyway: the first Windows VM's install.iso has one link,
//     a separate 5.26 GB copy (the .plans golden-image measurements).
func cloneOrCopy(src, dst string) error {
	if err := cloneFile(src, dst); err == nil {
		if flags, ok := fileFlags(dst); ok && flags&uchgFlag != 0 {
			return setFileFlags(dst, flags&^uchgFlag)
		}
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }() // read-only
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	// Close is CHECKED, not deferred away. A deferred close on a file being
	// written discards the error, and that error is where a full disk shows
	// up — the copy reports success and the file is short.
	if _, err := out.ReadFrom(in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// newUUID returns a random (version 4) UUID in the upper case UTM writes.
//
// No error: since Go 1.24 crypto/rand.Read "never returns an error, and always
// fills b entirely" (go doc crypto/rand Read) — it crashes the program instead.
// The error this used to return could never be non-nil, and two of its four
// callers already discarded it.
func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10
	return fmt.Sprintf("%X-%X-%X-%X-%X", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// randomMAC returns a QEMU-range locally administered address, so it can never
// collide with real hardware on the network.
func randomMAC() string {
	var b [3]byte
	// Once unchecked, and on failure every VM got 52:54:00:00:00:00, which is a
	// guaranteed L2 collision between any two of them on a shared network. Then
	// checked. Now neither: crypto/rand.Read cannot fail since Go 1.24 (see
	// newUUID), so the zero address cannot happen and the check was unreachable.
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("52:54:00:%02X:%02X:%02X", b[0], b[1], b[2])
}

// Config describes a VM to generate. Zero values are not useful; use NewConfig.
type Config struct {
	Name       string
	UUID       string
	MemoryMiB  int
	CPUCount   int
	MACAddress string

	// NoGPUAccel selects virtio-ramfb over virtio-ramfb-gl.
	//
	// Off by default, so the default is unchanged: accelerated. Turning it off
	// removes ONE of the two devices that block a durable suspend, and on its
	// own therefore buys nothing — the emulated NVMe blocks it too, and NVMe is
	// not optional (Windows ARM64 Setup finds no drive without it). It is
	// exposed so the experiment is repeatable, not because it is a fix.
	NoGPUAccel bool

	// Drives are emitted in order. Order matters: UTM assigns bootindex by
	// position, so the install medium must precede anything optional.
	Drives []Drive

	// guest is the system the machine is for (guest.go): its icon and note,
	// TPM, clock and display. The zero value is Windows.
	guest guestOS
}

// system is the guest this config is for: Windows unless it says otherwise.
func (c Config) system() guestOS {
	if c.guest.name == "" {
		return windowsGuest
	}
	return c.guest
}

// DisplayHardware is the display device this config will use.
func (c Config) DisplayHardware() string {
	if d := c.system().display; d != "" {
		return d
	}
	if c.NoGPUAccel {
		return displayRAMFB
	}
	return displayRAMFBAccel
}

// Drive is one entry in the VM's drive list.
type Drive struct {
	ID        string
	ImageName string // filename inside Data/
	Type      DriveType
	Interface DriveInterface
	ReadOnly  bool
}
type DriveType string

const (
	DriveDisk DriveType = "Disk"
	DriveCD   DriveType = "CD"
)

type DriveInterface string

const (
	// NVMe is required for the Windows system disk: Windows ARM64 has no inbox
	// VirtIO driver, so a VirtIO disk is invisible to Setup and it reports that
	// no drive can be found.
	IfaceNVMe DriveInterface = "NVMe"
	IfaceUSB  DriveInterface = "USB"
	// VirtIO is a Linux guest's system disk, and its seed CD: as a USB CD
	// cloud-init never saw the seed (linux_vm.go).
	IfaceVirtIO DriveInterface = "VirtIO"
)

// The display must be a RAMFB variant for Windows on aarch64.
//
// virtio-gpu-pci provides no framebuffer until a guest driver loads, and the
// arm "virt" machine has no legacy VGA to fall back on. The guest then boots
// with no output at all, which is indistinguishable from a hang — including
// the "Press any key to boot from CD" prompt being invisible. UTM's own wizard
// picks the ramfb variant for Windows guests for exactly this reason.
//
// The `-gl` suffix is a separate decision on top of that, and it is the one
// that matters here:
//
//	virtio-ramfb      framebuffer, no host GPU acceleration, SNAPSHOTS WORK
//	virtio-ramfb-gl   framebuffer, host GPU acceleration, snapshots REFUSED
//
// UTM says so outright when you try:
//
//	Failed to save VM snapshot. Usually this means at least one device does
//	not support snapshots. suspend is not supported when GPU acceleration
//	is enabled.
//
// Without snapshots, every boot has to be driven through the UEFI shell by
// typing a path and firing eight keypresses — which needs an unlocked Mac, a
// visible display window, and about two minutes, and has destroyed an install
// when surplus keypresses reached Setup's UI.
//
// With them, resuming restores RAM and never reaches firmware: no keystrokes,
// works with the screen locked, and returns in seconds. For a machine whose
// entire job is running console probes and a WebView2 window, host GPU
// acceleration buys nothing worth that.
const (
	displayRAMFB      = "virtio-ramfb"
	displayRAMFBAccel = "virtio-ramfb-gl"
)

// plistTemplate is the UTM v4 QEMU configuration.
//
// Two fields here are load-bearing and easy to lose to a "cleanup":
//
//   - PS2Controller is decoded with a non-optional decode() and has no default.
//     Omitting it fails the whole document with a generic "cannot import" error
//     that names no field.
//   - UsbBusSupport is an enum whose raw values are "2.0" and "3.0". "USB3_0"
//     looks plausible and is rejected the same opaque way.

// Plist renders the configuration as a UTM v4 config.plist.
func (c Config) Plist() (string, error) {
	if c.Name == "" || c.UUID == "" {
		return "", fmt.Errorf("utmvm: config needs a Name and UUID")
	}
	// Escaping cannot rescue a control character: XML 1.0 has no representation
	// for one, so the document would be malformed however it is written. Reject
	// the input instead of emitting a file UTM refuses with its usual
	// field-less "cannot import this VM". Found by fuzzing.
	if i := indexXMLIllegal(c.Name); i >= 0 {
		return "", fmt.Errorf("utmvm: VM name contains a byte XML cannot represent at offset %d (%q)", i, c.Name)
	}
	if len(c.Drives) == 0 {
		return "", fmt.Errorf("utmvm: config needs at least one drive")
	}

	var drives strings.Builder
	for _, d := range c.Drives {
		_, _ = fmt.Fprintf(&drives, driveTemplate, d.ID, d.ImageName, d.Type, d.Interface, plistBool(d.ReadOnly))
	}

	g := c.system()
	return fmt.Sprintf(plistTemplate,
		xmlEscape(c.Name), c.UUID, g.icon, xmlEscape(g.notes),
		c.MemoryMiB, c.CPUCount,
		plistBool(g.tpm), plistBool(g.localClock),
		drives.String(),
		c.DisplayHardware(),
		c.MACAddress,
	), nil
}

// plistBool is a boolean as a plist element's name.
func plistBool(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// xmlEscape covers the characters a VM name can plausibly contain. The plist is
// otherwise fixed text, so a full XML encoder would be more machinery than the
// problem needs.
func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}

// indexXMLIllegal returns the index of the first rune XML 1.0 cannot encode, or
// -1. Tab, newline and carriage return are the only control characters allowed.
//
// Invalid UTF-8 has to be checked separately: ranging over a string decodes bad
// bytes as RuneError, which is a perfectly legal character, so a lone 0x90 would
// pass the loop below and then produce a document Go's own XML parser rejects.
// Found by fuzzing.
func indexXMLIllegal(s string) int {
	if !utf8.ValidString(s) {
		for i := 0; i < len(s); {
			r, size := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && size == 1 {
				return i
			}
			i += size
		}
	}
	for i, r := range s {
		if r == 0x09 || r == 0x0A || r == 0x0D {
			continue
		}
		if r < 0x20 || (r >= 0xD800 && r <= 0xDFFF) || r == 0xFFFE || r == 0xFFFF {
			return i
		}
	}
	return -1
}

// PayloadOptions describes what goes onto the unattend medium.
type PayloadOptions struct {

	// SizeMiB sizes the image. It must fit the probes with room to spare.
	SizeMiB int
}

// BuildPayload writes the ISO9660 medium that makes the install unattended.
//
// A single image, because three different readers each need part of it:
// Windows Setup finds autounattend.xml at the root, the UEFI shell finds
// startup.nsh at the root, and the installed Windows finds the probes and
// run-all.cmd there too. Splitting
// them across separate media was the earlier design and it meant two images
// and an extra drive for no benefit.
func BuildPayload(imagePath string, opts PayloadOptions) error {
	if opts.SizeMiB == 0 {
		opts.SizeMiB = 256
	}
	// Deliberately an ISO9660 CD, not a FAT disk. Setup did not read
	// autounattend.xml from a FAT removable disk and silently fell back to an
	// interactive install; from a CD it applies. See isoBuildImage.

	stage, err := os.MkdirTemp("", "utm-vm-payload-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stage) }() // scratch

	if err := os.WriteFile(filepath.Join(stage, "autounattend.xml"), autounattendXML, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, "startup.nsh"), startupNSH, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, "run-all.cmd"), runAllCmd, 0o644); err != nil {
		return err
	}
	// Run at first logon by autounattend.xml; vm-repair pushes the same bytes.
	if err := os.WriteFile(filepath.Join(stage, "file-share.ps1"), fileShareScript, 0o644); err != nil {
		return err
	}

	// Probe binaries go at the ROOT, not in a subdirectory. go-diskfs's Joliet
	// encoding mangles names inside nested directories into UCS-2 garbage —
	// root entries survive intact. Flat is uglier and it works.

	return isoBuildImage(imagePath, stage, opts.SizeMiB, unattendLabel)
}

// Phase is where an unattended install has got to, inferred from the host side
// only — no guest agent, no screenshots.
type Phase string

const (
	PhaseBooting    Phase = "booting"      // firmware up, nothing written yet
	PhasePartition  Phase = "partitioning" // Setup has claimed the disk
	PhaseCopying    Phase = "copying"      // expanding the image
	PhaseFinalising Phase = "finalising"   // copy done, OOBE and first logon
	PhaseReady      Phase = "ready"        // guest agent answering
)

// These thresholds are rough by nature: they are read off block usage, which
// tracks the install loosely and varies with edition and updates. They exist to
// give a developer something better than a silent forty-minute wait, not to be
// precise. The only exact signal is PhaseReady, which is the agent responding.
const (
	partitionMiB = 64
	copyingMiB   = 1024
	finalMiB     = 11000
)

// Progress describes an install without needing anything inside the guest.
type Progress struct {
	Phase   Phase
	DiskMiB int64
	AgentUp bool
	// BootEntryWritten reports whether the guest has written EFI NVRAM. Windows
	// does this when Setup registers its own boot entry, so it is a reliable
	// marker that the copy phase finished — and it is observable from the host
	// as a file mtime.
	BootEntryWritten bool
}

// Inspect reports install progress from the host side alone.
func Inspect(vmRef, bundlePath string) Progress {
	var p Progress
	diskPath := DiskPath(bundlePath)
	if used, ok := diskUsage(diskPath); ok {
		p.DiskMiB = used >> 20
	}
	// Installed is answered by the DISK, not by file timestamps.
	//
	// This compared efi_vars.fd's mtime against config.plist's, needing a full
	// minute between them. Both are wrong in both directions: UTM writes
	// efi_vars.fd on every power-on, so a VM merely booted once looked
	// installed; and anything that rewrites config.plist — a settings change in
	// UTM's UI, or this tool ejecting the install medium — made a genuinely
	// installed VM look empty. That second case is not hypothetical: ejecting
	// the disc is now part of the install, and it broke the check that decides
	// whether to reinstall, under a comment saying reinstalling would destroy
	// the VM.
	//
	// Windows cannot register a boot entry without writing the disk, and
	// nothing else writes gigabytes to it. The firmware variables file existing
	// at all confirms the machine has been powered on.
	if _, err := os.Stat(bundlePath + "/Data/efi_vars.fd"); err == nil {
		p.BootEntryWritten = p.DiskMiB >= copyingMiB
	}

	p.AgentUp = Named(vmRef).AgentReady()

	switch {
	case p.AgentUp:
		p.Phase = PhaseReady
	case p.DiskMiB >= finalMiB || p.BootEntryWritten:
		p.Phase = PhaseFinalising
	case p.DiskMiB >= copyingMiB:
		p.Phase = PhaseCopying
	case p.DiskMiB >= partitionMiB:
		p.Phase = PhasePartition
	default:
		p.Phase = PhaseBooting
	}
	return p
}

// InstallOptions controls the unattended install driver.
type InstallOptions struct {
	VMRef      string
	BundlePath string
	Media      string // the ISO the bundle was made from; decides whether the first boot needs typing
	Timeout    time.Duration
	Log        io.Writer
}

// RunInstall drives an unattended install to completion without supervision.
//
// This exists because a Windows install has TWO boot phases, and driving only
// the first is what made every previous run need a human. Setup boots from the
// installer, copies files, then REBOOTS — landing back in UTM's UEFI shell,
// where it needs a different boot, off the ESP this time. Nothing did that, so
// the install sat at a shell prompt until someone noticed and typed a path.
//
// The state machine here is deliberately conservative about when it types:
//
//   - it only sends a boot command when progress has STALLED, never on a timer,
//     because keystrokes sent into a live Setup land in its UI and have
//     destroyed an install before;
//   - it picks which boot to send from observed state — installer while the
//     disk is untouched, ESP once Windows has written files — rather than
//     trying them in sequence;
//   - it stops entirely once the agent answers.
func RunInstall(opts InstallOptions) error {
	if opts.Timeout == 0 {
		opts.Timeout = 45 * time.Minute
	}
	logf := func(format string, a ...any) {
		if opts.Log != nil {
			_, _ = fmt.Fprintf(opts.Log, format+"\n", a...)
		}
	}

	// Media mastered with efisys_noprompt.bin boots itself. Driving the UEFI
	// shell then types fs0:, an EFI path and eight Enters into Setup, which is
	// already showing its language dialog — the exact accident that once left
	// EFI-path fragments in the Product key field, and which turns an
	// unattended install into an interactive one.
	//
	// So the media is asked whether it needs driving, rather than assumed to.
	// Asked of the media the bundle was made from, by inode. It was asked of
	// the bundle's install.iso, a hardlink to the media — except that it had
	// not been one on the first Windows VM (links=1, a separate 5 GB copy), and is not
	// one now that UTM imports the bundle as a clone. A different inode made
	// this answer "not self-booting", which is the answer that types at Setup.
	media := opts.Media
	if media == "" {
		media = filepath.Join(opts.BundlePath, bundleData, installISO)
	}
	selfBooting := isoIsSelfBooting(media)

	// Always with a display, even for self-booting media. The FIRST boot needs
	// no keystrokes, but the second does — Setup reboots and must be pointed at
	// the ESP — and UTM routes input through the display window, so a headless
	// VM silently swallows them.
	vm := Named(opts.VMRef)
	if !vm.IsRunning() {
		if err := vm.StartWithDisplay(logf); err != nil {
			return err
		}
		if selfBooting {
			logf("started — this medium boots itself, so nothing is typed at the installer")
		} else {
			logf("started with a display (keystrokes need one)")
		}
	}
	// Let the firmware enumerate and settle on the shell prompt.
	time.Sleep(30 * time.Second)

	deadline := time.Now().Add(opts.Timeout)
	var lastMiB int64 = -1
	var stalls int
	var lastPhase Phase
	var assists int

	for time.Now().Before(deadline) {
		p := Inspect(opts.VMRef, opts.BundlePath)

		if p.Phase != lastPhase {
			logf("%s", p)
			// One shot per phase change. An install is 45 minutes of a number
			// going up, and the number cannot tell you that Setup is sitting on
			// a dialog — the picture can.
			if shot, sErr := Shot(opts.VMRef, string(p.Phase)); sErr == nil {
				logf("   %s", Home(shot))
			} else {
				logf("   (no screenshot: %v)", sErr)
			}
			lastPhase = p.Phase
		}
		if p.AgentUp {
			logf("guest agent is answering")
			if err := finishInstall(opts.VMRef, logf); err != nil {
				return err
			}
			logf("install complete")
			if shot, sErr := Shot(opts.VMRef, "ready"); sErr == nil {
				logf("   %s", Home(shot))
			}
			return nil
		}

		if p.DiskMiB > lastMiB {
			lastMiB, stalls = p.DiskMiB, 0
		} else {
			stalls++
		}

		// Three consecutive quiet samples (~90s). Long enough that a slow copy
		// phase is not mistaken for a stall, short enough not to waste the wait.
		if stalls >= 3 {
			stalls = 0
			// Windows is on the disk: a quiet disk now is Windows working
			// (specialize, OOBE, first-logon commands), never something to
			// stop or type at. Measured 1 Oct 2026 on g1: the firmware booted
			// Windows' own boot entry with the install CD still attached, and
			// the desktop was up while the guest tools were still installing.
			// This loop read that as a stall, hard-stopped the VM in the
			// middle of the first-logon commands (so the guest tools never
			// installed) and, after the restart, typed a boot path into the
			// Start menu's search box. The install medium now comes out after
			// the agent answers, below.
			if p.DiskMiB >= partitionMiB {
				logf("%s — quiet; Windows is on the disk, so waiting for the agent, not stopping or typing", p)
				time.Sleep(30 * time.Second)
				continue
			}
			// selfBooting describes the INSTALL MEDIUM: the first boot needs
			// no typing. Not counted as an attempt.
			if selfBooting {
				logf("%s — waiting; this medium boots itself", p)
				time.Sleep(30 * time.Second)
				continue
			}
			target, what := BootInstaller, "installer"
			assists++
			if assists > 6 {
				shot, _ := Shot(opts.VMRef, "gave-up")
				return fmt.Errorf("stalled at %s after %d boot attempts.\n"+
					"  What it looks like right now: %s", p, assists, Home(shot))
			}
			logf("stalled at %s — booting %s (attempt %d)", p, what, assists)
			// Photograph BEFORE typing. If the keystrokes go somewhere wrong,
			// this is the only record of where they went.
			if shot, sErr := Shot(opts.VMRef, fmt.Sprintf("stalled-%d", assists)); sErr == nil {
				logf("   %s", Home(shot))
			} else {
				logf("   (no screenshot: %v)", sErr)
			}
			if err := BootAssistOn(opts.VMRef, target, ""); err != nil {
				return err
			}
		}
		time.Sleep(30 * time.Second)
	}
	return fmt.Errorf("install did not finish within %s (last: %s)",
		opts.Timeout, Inspect(opts.VMRef, opts.BundlePath))
}

// BootTarget is what to boot from the UEFI shell.
type BootTarget int

const (
	// BootInstaller starts Windows Setup from the install medium. Uses the
	// _noprompt loader so no keypress is needed; the default bootaa64.efi waits
	// about five seconds for one and then gives up.
	BootInstaller BootTarget = iota

	// BootInstalled starts an installed Windows from the ESP.
	BootInstalled
)

// BootAssistOn drives the shell using a specific filesystem, e.g. "fs2:".
// Empty means fs0:, where the install medium has always been found.
func BootAssistOn(vmRef string, target BootTarget, override string) error {
	return bootAssist(vmRef, target, override, "")
}
func bootAssist(vmRef string, target BootTarget, override, diskPath string) error {
	var paths []string
	switch target {
	case BootInstalled:
		paths = []string{`\efi\microsoft\boot\bootmgfw.efi`}
	default:
		// bootaa64.efi, not cdboot_noprompt.efi.
		//
		// _noprompt looks like the better choice — it skips the "Press any key
		// to boot from CD" wait — but invoked from the shell on this firmware it
		// returns to the prompt immediately without booting and without an
		// error. bootaa64.efi does boot, and the single Enter this script sends
		// afterwards answers its prompt. Proven beats tidy.
		paths = []string{
			`\efi\boot\bootaa64.efi`,
			`\efi\microsoft\boot\cdboot_noprompt.efi`,
		}
	}

	// Booting an INSTALLED Windows is a different problem from booting the
	// installer, and needs a loop where the installer must not have one.
	//
	// The ESP lives on the NVMe disk, whose filesystem number depends on how
	// many CDs are attached and whether Windows has partitioned yet — it is not
	// fs0, which is the install CD. Guessing one number fails silently.
	//
	// Retrying is safe here in a way it is not for the installer: until Windows
	// boots there is only the UEFI shell to type into, and once it boots the
	// loop stops. The installer case is different because Setup's UI appears
	// while typing may still be in flight, which is what destroyed an install.
	if target == BootInstalled && override == "" {
		order := []string{"fs2:", "fs3:", "fs1:", "fs4:", "fs0:"}
		start, _ := diskUsage(diskPath)
		for _, fsn := range order {
			if err := typeBootCommand(vmRef, fsn, paths[0]); err != nil {
				return err
			}
			for i := 0; i < 4; i++ {
				time.Sleep(10 * time.Second)
				if Named(vmRef).AgentReady() {
					return nil
				}
				// The disk is watched as well as the agent. With
				// Options.NoGuestTools the agent NEVER answers, so waiting on it
				// alone meant the loop moved to the next filesystem and typed a
				// boot path into a Windows that had already started — the exact
				// thing the comment above says cannot happen.
				if diskPath != "" {
					if now, ok := diskUsage(diskPath); ok && now > start+(64<<20) {
						return nil
					}
				}
			}
		}
		// Exhausting every candidate is a failure. Returning nil here reported
		// success after five failed boots and 200 seconds of keystrokes.
		return fmt.Errorf("utmvm: none of %v booted %s", order, vmRef)
	}

	// ONE attempt. Not a loop.
	//
	// Looping over candidates is actively destructive and this is not a
	// theoretical concern: it happened. Windows Setup boots into WinPE, which
	// runs entirely in RAM and writes nothing to disk for minutes, so a
	// disk-growth check cannot tell "still booting" from "did not boot". The
	// loop concluded failure, typed the next candidate, and those characters
	// landed in Setup's UI — they were found sitting in the Product key field
	// as "FFBTB-T64FF-2FMCR-FTBTC-DBTNP", fragments of `fs1:` and an EFI path.
	//
	// There is no reliable way to detect success from outside the guest before
	// disk writes begin, so guessing is not allowed. The install medium is the
	// first CD attached and lands on fs0 in every observed case; if that ever
	// changes, the caller retries deliberately with a different Filesystem.
	fsn := "fs0:"
	if override != "" {
		fsn = override
	}
	return typeBootCommand(vmRef, fsn, paths[0])
}
func typeBootCommand(vmRef, fsn, path string) error {
	script := fmt.Sprintf(bootScript,
		keystrokeDelay.Seconds(), vmRef, fsn, path)

	cmd := utmCommand(context.Background(), "osascript", "-e", script)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("sending keystrokes to %s: %w: %s", vmRef, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// ---- how much room a Windows install needs ----

// SchemaConfigurationVersion is the value UTM v4 accepts. UTM rejects anything
// higher outright, so a major-version jump is a real compatibility signal
// rather than cosmetic drift.
const SchemaConfigurationVersion = 4

// A Windows 11 install consumes roughly this much once it settles. The sparse
// disk starts near zero, so the free-space figure at creation time is
// misleading — the cost arrives later, during install, when failing is most
// expensive.
const WindowsInstallBytes = 30 << 30

// SpaceCheck reports whether a target directory can host an install.
type SpaceCheck struct {
	FreeBytes     int64
	RequiredBytes int64
	ISOBytes      int64 // 0 when the ISO is hardlinked and therefore free
	OK            bool
}

func (s SpaceCheck) String() string {
	return fmt.Sprintf("%s free, ~%s needed", HumanBytes(s.FreeBytes), HumanBytes(s.RequiredBytes))
}

// CheckSpace verifies there is room before a VM is created.
//
// Worth doing up front because the failure mode is so bad: the sparse disk and
// hardlinked ISO make a new bundle look almost free, then Windows Setup runs
// out of space mid-install and leaves a corrupt VM that has to be rebuilt from
// scratch — after a 20-minute wait.
//
// The ISO costs nothing when it can be hardlinked into the same volume, so it
// is only counted when a copy would be needed.
func CheckSpace(targetDir, isoPath string) (SpaceCheck, error) {
	var s SpaceCheck

	free, err := statfsAvailable(targetDir)
	if err != nil {
		return s, fmt.Errorf("checking free space on %s: %w", targetDir, err)
	}
	s.FreeBytes = free
	s.RequiredBytes = WindowsInstallBytes

	if isoPath != "" && !sameVolume(targetDir, isoPath) {
		if n, err := fileSize(isoPath); err == nil {
			s.ISOBytes = n
			s.RequiredBytes += n
		}
	}

	s.OK = s.FreeBytes >= s.RequiredBytes
	return s, nil
}

// sameVolume reports whether two paths live on one filesystem, in which case a
// hardlink works and the ISO is free.
//
// A false answer only costs an over-estimate of the space needed, which is the
// safe direction — so a platform that cannot tell says no.
func sameVolume(a, b string) bool { return sameDevice(a, b) }

func fileSize(p string) (int64, error) {
	fi, err := os.Stat(p)
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

// ---- the assets vm-create renders, in the file that renders them ----
//
// An embed belongs beside its only consumer. These were split across app.go and
// vm.go while every user of them is here, so "where does the answer file come
// from" needed two files to answer.

// The answer file and boot script are embedded so the binary is self-contained:
// a developer clones, builds, runs. Shipping them as loose files next to the
// executable is how tools break when moved.
var (
	//go:embed assets/autounattend.xml
	autounattendXML []byte

	//go:embed assets/startup.nsh
	startupNSH []byte

	// The probe runner ships with the tool rather than being supplied by the
	// caller. It was previously expected to appear in the -probes directory,
	// which meant `probe` could never work as shipped: nothing generated it.
	//go:embed assets/run-all.cmd
	runAllCmd []byte
)

// Package utmvm generates UTM virtual machine bundles without the UTM GUI.
//
// A .utm is a directory holding config.plist plus a Data/ subdirectory. UTM
// discovers bundles in its Documents folder at launch, so writing one there is
// equivalent to clicking through the wizard — but repeatable, diffable and
// runnable from CI.
//
// The plist is emitted as plain XML rather than through a plist library: the
// document is a fixed shape, and the schema is version-specific enough that
// being able to read the exact bytes we produce is worth more than the
// abstraction. Every field below was verified against UTM's own Swift source
// at the v4.7.5 tag, not main — main was two majors ahead and disagreed.
// The plist templates live in assets/ as real files rather than inline Go
// strings. They are XML that gets compared against UTM's own output when
// something breaks, and diffing a file beats diffing a quoted constant.
var (
	//go:embed assets/config.plist.tmpl
	plistTemplate string

	//go:embed assets/drive.plist.tmpl
	driveTemplate string
)

// The AppleScript lives in assets/ so it can be read and tested as a script,
// not unpicked from a Go string literal full of escaped quotes.
//
//go:embed assets/boot.applescript
var bootScript string
