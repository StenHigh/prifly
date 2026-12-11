package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

type resetInode struct {
	Device uint64 `json:"device"`
	Inode  uint64 `json:"inode"`
}

type resetFileID struct {
	resetInode
	Mode os.FileMode `json:"mode"`
	UID  uint32      `json:"uid"`
}

type resetDiskUsage struct {
	bytes int64
	links uint64
	seen  uint64
}

type resetPath struct {
	path     string
	kind     string
	optional bool
}

type resetSources struct {
	authorities []string
	paths       []resetPath
}

func discoverResetSources(opts InstallationResetOptions, view *InstallationResetView) (resetSources, error) {
	var sources resetSources
	bases := []struct{ dir, authorities string }{{opts.UserDir, "authorities"}, {opts.LegacyDir, "projects"}}
	for _, base := range bases {
		if base.dir == "" {
			continue
		}
		if !filepath.IsAbs(base.dir) || filepath.Clean(base.dir) != base.dir || base.dir == string(filepath.Separator) {
			return sources, fault("reset_unsafe_root", "the user data directory must be an absolute non-root path")
		}
		if _, err := resetPathID(base.dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
			view.block(base.dir, err)
			continue
		}
		dir := filepath.Join(base.dir, base.authorities)
		view.SearchRoots = append(view.SearchRoots, dir)
		for _, entry := range resetReadDir(view, dir) {
			path := filepath.Join(dir, entry.Name())
			if len(entry.Name()) == 64 && resetHex(entry.Name()) {
				addResetCandidate(view, &sources, path, false)
			}
		}
		monitor := filepath.Join(base.dir, "monitor")
		registry := filepath.Join(monitor, "sources")
		view.SearchRoots = append(view.SearchRoots, registry)
		for _, entry := range resetReadDir(view, registry) {
			path := filepath.Join(registry, entry.Name())
			if len(entry.Name()) != 64 || !resetHex(entry.Name()) {
				continue
			}
			root, err := readLocal(registry, entry.Name(), 32768)
			if err != nil {
				view.block(path, err)
				continue
			}
			target := string(root)
			if sum := sha256.Sum256(root); hex.EncodeToString(sum[:]) != entry.Name() ||
				!filepath.IsAbs(target) || filepath.Clean(target) != target {
				view.block(path, errors.New("invalid Authority registration"))
				continue
			}
			if _, err := os.Stat(target); err != nil {
				view.block(target, err)
				continue
			}
			addResetCandidate(view, &sources, target, false)
			sources.paths = append(sources.paths, resetPath{path, "registration", false})
		}
		sources.paths = append(sources.paths, resetPath{filepath.Join(monitor, "server.log"), "monitor_log", true})
	}
	for _, path := range opts.ScanRoots {
		abs, err := filepath.Abs(path)
		if err != nil {
			return sources, err
		}
		view.SearchRoots = append(view.SearchRoots, abs)
		root, err := filepath.EvalSymlinks(abs)
		if err != nil {
			view.block(abs, err)
			continue
		}
		scanResetRoot(view, &sources, root)
	}
	view.SearchRoots = resetUniquePaths(view.SearchRoots)
	sources.authorities = resetUniquePaths(sources.authorities)
	slices.SortFunc(sources.paths, func(a, b resetPath) int { return strings.Compare(a.path, b.path) })
	sources.paths = slices.CompactFunc(sources.paths, func(a, b resetPath) bool { return a.path == b.path })
	return sources, nil
}

func resetReadDir(view *InstallationResetView, dir string) []os.DirEntry {
	if _, err := resetPathID(dir); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			view.block(dir, err)
		}
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		view.block(dir, err)
	}
	return entries
}

func addResetCandidate(view *InstallationResetView, sources *resetSources, path string, explicit bool) {
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		if explicit || !errors.Is(err, fs.ErrNotExist) {
			view.block(path, err)
		}
		return
	}
	installed := filepath.Join(canonical, resetInstallationFile)
	if _, err := os.Lstat(installed); err == nil {
		sources.authorities = append(sources.authorities, canonical)
	} else if explicit || !errors.Is(err, fs.ErrNotExist) {
		view.block(path, err)
	} else if _, err := os.Lstat(filepath.Join(canonical, "prifly.json")); err == nil || !errors.Is(err, fs.ErrNotExist) {
		view.block(path, errors.New("verifiable installation is missing for this Authority configuration"))
	}
}

func scanResetRoot(view *InstallationResetView, sources *resetSources, root string) {
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() {
			return nil
		}
		if path != root && (entry.Name() == ".git" || entry.Name() == ".prifly") {
			return filepath.SkipDir
		}
		marker := filepath.Join(path, resetInstallationFile)
		if _, err := os.Lstat(marker); err == nil {
			addResetCandidate(view, sources, path, true)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	})
	if err != nil {
		view.block(root, err)
	}
}

func resetHex(value string) bool {
	_, err := hex.DecodeString(value)
	return err == nil && strings.ToLower(value) == value
}

func resetStatID(info os.FileInfo) (resetFileID, *syscall.Stat_t, error) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return resetFileID{}, nil, errors.New("filesystem identity unavailable")
	}
	return resetFileID{resetInode{uint64(st.Dev), st.Ino}, info.Mode().Type(), st.Uid}, st, nil
}

// File paths may end in a symlink when measured by a tree walk. A deletion
// target and all its ancestors must have their exact canonical spelling.
func resetPathID(path string) (resetFileID, error) {
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return resetFileID{}, err
	}
	if canonical != path {
		return resetFileID{}, fault("reset_unsafe_path", "path is a symlink or has a symlink ancestor")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return resetFileID{}, err
	}
	id, _, err := resetStatID(info)
	if err == nil && id.UID != uint32(os.Geteuid()) {
		err = fault("reset_owner_mismatch", "path belongs to another OS user")
	}
	return id, err
}

func inspectResetPath(path resetPath, exempt map[string]bool, totals map[resetInode]resetDiskUsage) (resetObject, error) {
	obj := resetObject{Kind: path.kind, Path: path.path}
	id, err := resetPathID(path.path)
	if err != nil {
		return obj, err
	}
	obj.File = id
	if id.Mode != 0 && id.Mode != os.ModeDir ||
		(id.Mode == os.ModeDir && (path.kind == "registration" || path.kind == "monitor_log" || path.kind == "installation")) {
		return obj, fault("reset_unsafe_path", "unexpected file type in the reset scope")
	}
	tree, bytes, err := resetTreeProof(path.path, id.Device, exempt, totals, false)
	obj.Proof, obj.Bytes = tree, bytes
	return obj, err
}

func resetTreeProof(path string, device uint64, exempt map[string]bool, totals map[resetInode]resetDiskUsage, worktree bool) (string, int64, error) {
	return reviewResetTree(path, device, exempt, totals, worktree, nil)
}

func reviewResetTree(path string, device uint64, exempt map[string]bool, totals map[resetInode]resetDiskUsage, worktree bool, entries map[string]string) (string, int64, error) {
	if err := verifyResetMountBoundary(path); err != nil {
		return "", 0, err
	}
	sum := sha256.New()
	var bytes int64
	err := filepath.WalkDir(path, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if exempt[name] {
			return filepath.SkipDir
		}
		if entry.Name() == ".git" && (!worktree || filepath.Dir(name) != path) {
			return fault("reset_repository_protected", "the removal target contains an independent Git repository: "+filepath.Dir(name))
		}
		if entry.IsDir() && resetBareRepository(name) {
			return fault("reset_repository_protected", "the removal target contains a bare Git repository: "+name)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		id, st, err := resetStatID(info)
		if err != nil {
			return err
		}
		if id.UID != uint32(os.Geteuid()) || id.Device != device {
			return fault("reset_unsafe_path", "the removal target crosses an owner or filesystem boundary: "+name)
		}
		rel, err := filepath.Rel(path, name)
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			elem := totals[id.resetInode]
			if elem.seen == 0 {
				elem.bytes = int64(st.Blocks) * 512
				elem.links = uint64(st.Nlink)
				bytes += elem.bytes
			}
			elem.seen++
			totals[id.resetInode] = elem
		}
		includeContent := worktree || name == path
		if entries == nil {
			return writeResetEntry(sum, name, rel, info, id, includeContent)
		}
		entrySum := sha256.New()
		if err := writeResetEntry(io.MultiWriter(sum, entrySum), name, rel, info, id, includeContent); err != nil {
			return err
		}
		entries[rel] = "sha256:" + hex.EncodeToString(entrySum.Sum(nil))
		return nil
	})
	return "sha256:" + hex.EncodeToString(sum.Sum(nil)), bytes, err
}

func writeResetEntry(out io.Writer, name, rel string, info fs.FileInfo, id resetFileID, includeContent bool) error {
	fmt.Fprintf(out, "%s\x00%d %d %d %d\x00", rel, id.Device, id.Inode, info.Mode(), id.UID)
	if !info.IsDir() {
		fmt.Fprintf(out, "%d %d\x00", info.Size(), info.ModTime().UnixNano())
	}
	switch {
	case info.Mode().IsRegular():
		if includeContent {
			if err := resetHashFile(name, out); err != nil {
				return err
			}
		}
	case info.Mode()&os.ModeSymlink != 0:
		link, err := os.Readlink(name)
		if err != nil {
			return err
		}
		fmt.Fprint(out, strconv.Quote(link))
	case !info.IsDir():
		return fault("reset_unsafe_path", "unsupported special file in the removal target: "+name)
	}
	fmt.Fprint(out, "\x00")
	return nil
}

func verifyResetMountBoundary(path string) error {
	if runtime.GOOS != "linux" {
		return nil // stat device identity also excludes mounted volumes.
	}
	// A Linux bind mount can share the parent directory's device number.
	// It is still a store outside the confirmed path's ownership boundary.
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return wrapFault("reset_mounts_unavailable", "cannot verify the filesystem mount boundary", err)
	}
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, "\\")
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 6 {
			mount := unescape.Replace(fields[4])
			if resetContains(path, mount) {
				return fault("reset_mount_protected", "the removal target includes a mounted filesystem: "+mount)
			}
		}
	}
	return nil
}

func resetHashFile(path string, out io.Writer) error {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fault("reset_unsafe_path", "the reviewed file changed type")
	}
	_, err = io.Copy(out, f)
	return err
}

func resetBareRepository(dir string) bool {
	for _, entry := range []string{"HEAD", "objects", "refs"} {
		if _, err := os.Lstat(filepath.Join(dir, entry)); err != nil {
			return false
		}
	}
	return true
}

func resetFreedBytes(totals map[resetInode]resetDiskUsage) int64 {
	var bytes int64
	for _, elem := range totals {
		if elem.seen >= elem.links {
			bytes += elem.bytes
		}
	}
	return bytes
}

func resetGitTracks(ctx context.Context, root, path string) (bool, error) {
	result, err := resetGit(ctx, root, "ls-files", "-z", "--", ":(literal)"+path)
	return result != "", err
}
