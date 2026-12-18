package server

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/EstebanForge/pi-couch/internal/pi"
)

// The session workdir's _artifacts folder is the second artifact
// source (ADR-0017 amendment 2026-12-15): skills stash deliverables
// there and the panel lists them without a transcript declaration.
// Files serve in place, so nothing is copied and the retention sweep
// never touches them.

const (
	fsArtifactsName  = "_artifacts"
	fsArtifactsFiles = 200
	fsArtifactsDepth = 3
)

// archiveDirName is the folder a phone delete moves a workdir file
// into: same tree, same filesystem, nothing unlinked. Both listers
// (here and the herdr-artifact CLI the herdr-limon mod reads through)
// skip it, so the move is the whole tombstone.
const archiveDirName = "archive"

// extKind maps a file name to the panel kind by extension; anything
// else is a file row the browser tab owns.
func extKind(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".html", ".htm":
		return "html"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return "images"
	case ".md", ".markdown":
		return "markdown"
	default:
		return "file"
	}
}

// fsRefSafe: one slash-separated path under _artifacts. Every segment
// must pass ArtifactRefSafe, so no empty, dot-dot or absolute piece
// can ride the wildcard route.
func fsRefSafe(ref string) bool {
	if ref == "" || len(ref) > 500 {
		return false
	}
	for _, seg := range strings.Split(ref, "/") {
		if !pi.ArtifactRefSafe(seg) {
			return false
		}
	}
	return true
}

// fsArtifacts lists the workdir's _artifacts files as panel entries,
// newest first. Guards fail closed: the folder itself must be a real
// directory (a symlink escapes the workdir), each listed entry must be
// a regular file, and depth plus count are capped.
func (a *app) fsArtifacts(cwd string) []pi.Artifact {
	if cwd == "" {
		return nil
	}
	root := filepath.Join(cwd, fsArtifactsName)
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		return nil
	}
	var arts []pi.Artifact
	count := 0
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable subtree: skip it, list the rest
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil || rel == "." {
			return nil
		}
		slashRel := filepath.ToSlash(rel)
		if d.IsDir() {
			// A dir this deep can only hold depth-exceeding files.
			if strings.Count(slashRel, "/")+1 >= fsArtifactsDepth {
				return filepath.SkipDir
			}
			if slashRel == archiveDirName {
				return filepath.SkipDir
			}
			return nil
		}
		// Dotfiles are macOS metadata sidecars and editor droppings,
		// never deliverables; hidden dirs stay hidden too.
		if strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if count >= fsArtifactsFiles {
			return filepath.SkipAll
		}
		count++
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		arts = append(arts, pi.Artifact{
			Seq:   -count,
			ID:    "fs:" + slashRel,
			Kind:  extKind(d.Name()),
			Title: slashRel,
			Time:  info.ModTime().UnixMilli(),
			Refs:  []string{slashRel},
			Src:   "fs",
		})
		return nil
	})
	if walkErr != nil {
		return nil
	}
	sort.SliceStable(arts, func(i, j int) bool { return arts[i].Time > arts[j].Time })
	return arts
}

// apiArtifactPath dispatches the artifact door shapes the dedicated
// seq/file/ref route does not cover: fs/<path> serves a workdir file,
// everything else 404s. ServeMux cannot register fs/{path...} beside
// {seq}/file/{ref} - neither pattern is more specific, so the mux
// panics on both.
func (a *app) apiArtifactPath(w http.ResponseWriter, r *http.Request) {
	rest := r.PathValue("rest")
	if !strings.HasPrefix(rest, "fs/") {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	r.SetPathValue("path", strings.TrimPrefix(rest, "fs/"))
	a.apiArtifactFsFile(w, r)
}

// apiArtifactFsFile serves one workdir _artifacts file in place. The
// bytes stay the skill's to edit: revalidating cache, not the declared
// door's write-once immutable one.
func (a *app) apiArtifactFsFile(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	meta, ok := a.idx.Meta(key)
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	rel := r.PathValue("path")
	// Same dotfile rule as the scan: what it will not list, this door
	// will not serve.
	for _, seg := range strings.Split(rel, "/") {
		if strings.HasPrefix(seg, ".") {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	}
	if rel == archiveDirName || strings.HasPrefix(rel, archiveDirName+"/") {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if !fsRefSafe(rel) || strings.Count(rel, "/")+1 > fsArtifactsDepth {
		// Same depth cap as the scan: what the panel cannot list, this
		// door cannot serve either.
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	full := filepath.Join(meta.Cwd, fsArtifactsName, filepath.FromSlash(rel))
	if info, err := os.Lstat(full); err != nil || !info.Mode().IsRegular() {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	f, err := os.Open(full)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	var mime string
	switch extKind(rel) {
	case "html":
		// typed by extension, not sniffed: svg- or xml-led pages sniff
		// to text/plain and render as source
		mime = "text/html; charset=utf-8"
	case "images":
		head := make([]byte, 512)
		n, _ := f.Read(head)
		f.Seek(0, 0)
		sniffed := http.DetectContentType(head[:n])
		if !imageMime[sniffed] {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		mime = sniffed
	case "markdown":
		mime = "text/markdown; charset=utf-8"
	default:
		mime = "application/octet-stream"
	}
	serveArtifact(w, r, filepath.Base(rel), f, mime, false)
}

// archiveFsArtifact moves one workdir _artifacts file (slash path)
// into the archive folder, mirroring its subpath. The rename stays on
// one filesystem, so it is atomic; a file already gone or outside the
// scan's rules is an error, not a no-op.
func (a *app) archiveFsArtifact(cwd, rel string) error {
	if cwd == "" || !fsRefSafe(rel) || strings.Count(rel, "/")+1 > fsArtifactsDepth {
		return os.ErrNotExist
	}
	root := filepath.Join(cwd, fsArtifactsName)
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		return os.ErrNotExist
	}
	if rel == archiveDirName || strings.HasPrefix(rel, archiveDirName+"/") {
		return os.ErrNotExist
	}
	src := filepath.Join(root, filepath.FromSlash(rel))
	info, err := os.Lstat(src)
	if err != nil || !info.Mode().IsRegular() {
		return err
	}
	dst := filepath.Join(root, archiveDirName, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.Rename(src, dst)
}

// archiveDeclaredArtifact parks a declared artifact: the stored refs
// move under the session's archived/ folder and a zero-byte marker
// named for the declaration's id hides ref-less kinds. Best effort on
// refs: a marker alone hides the row even when a ref already left.
func (a *app) archiveDeclaredArtifact(meta pi.SessionMeta, art *pi.Artifact) error {
	uuid := pi.SessionUUID(meta)
	dir := filepath.Join(a.artifactsDir, uuid, archivedDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, ref := range art.Refs {
		if ref == archivedDirName || !pi.ArtifactRefSafe(ref) {
			continue
		}
		_ = os.Rename(filepath.Join(a.artifactsDir, uuid, ref), filepath.Join(dir, ref))
	}
	if art.ID == "" || !pi.ArtifactRefSafe(art.ID) {
		return os.ErrInvalid
	}
	return os.WriteFile(filepath.Join(dir, art.ID), nil, 0o644)
}
