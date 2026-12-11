// Package notebook finds, creates, moves and checks folio notebooks.
//
// A store is a folder named notebooks/ holding a .folio marker, in an owner
// folder; it holds one notebook per project of that owner, named after the
// project's folder. Two layouts place it:
//
//   - beside the code: the store ~/<host>/<owner>/notebooks serves the
//     projects ~/<host>/<owner>/<repo>;
//   - by role: the store ~/notes/<owner>/notebooks serves the projects
//     ~/src/<host>/<owner>/<repo>, of any host.
//
// A local notebook is a notes/ folder inside the folder it serves. Either kind
// of notebook holds a .notebook marker.
package notebook

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dixie6502/folio/internal/gitcmd"
)

// Names of the folders and markers that make up the layout.
const (
	StoreDir       = "notebooks"
	StoreMarker    = ".folio"
	NotebookMarker = ".notebook"
	LocalDir       = "notes"
	TemplateDir    = ".template"
)

// The top folders of the layout by role: code in ~/src/<host>/<owner>/<repo>,
// stores in ~/notes/<owner>/notebooks.
const (
	codeRoot  = "src"
	notesRoot = "notes"
)

// storeDepth is how many folders below ~ a store sits:
// ~/<host>/<owner>/notebooks, or ~/notes/<owner>/notebooks.
const storeDepth = 3

// codeDepth is how many folders below ~ a project sits in the layout by role:
// ~/src/<host>/<owner>/<repo>.
const codeDepth = 4

// ErrNoNotebook means the folder has no notebook.
var ErrNoNotebook = errors.New("no notebook here: folio init")

// Env holds the paths folio works from, symlinks resolved.
type Env struct {
	Home     string // the user's home folder
	Template string // the global template folder (may not exist)
}

// NewEnv reads the environment: $HOME and $XDG_CONFIG_HOME.
func NewEnv() (Env, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Env{}, err
	}
	config := os.Getenv("XDG_CONFIG_HOME")
	if config == "" {
		config = filepath.Join(home, ".config")
	}
	return Env{Home: physical(home), Template: filepath.Join(config, "folio", "template")}, nil
}

// location is where a folder stands relative to the notebook layout.
type location struct {
	dir      string // the folder, symlinks resolved
	store    string // the store dir lies in, if any; the fields below are then unset
	ref      string // the folder a notebook belongs to (a repository's main checkout)
	inRepo   bool   // whether ref is a repository
	notebook string // ref's notebook in its owner's store; "" without a store
}

// locate works out where folder dir stands; it fails on a clash.
func (e Env) locate(dir string) (location, error) {
	here := location{dir: physical(dir)}
	if store, ok := e.enclosingStore(here.dir); ok {
		here.store = store
		return here, nil
	}
	here.ref, here.inRepo = referenceFolder(here.dir)
	var err error
	here.notebook, err = e.storeNotebook(here.ref)
	return here, err
}

// Find returns the notebook of folder dir: inside a store, the notebook dir
// lies in; else the reference folder's notebook in its owner's store; else
// the nearest local notes/ from dir up to, not including, the home folder.
func (e Env) Find(dir string) (string, error) {
	here, err := e.locate(dir)
	if err != nil {
		return "", err
	}
	if here.store != "" {
		for d := here.dir; d != here.store; d = filepath.Dir(d) {
			if IsNotebook(d) {
				return d, nil
			}
		}
		return "", fmt.Errorf("inside the store %s, but not in a notebook", here.store)
	}
	if here.notebook != "" && IsNotebook(here.notebook) {
		return here.notebook, nil
	}
	for d := here.dir; d != e.Home && d != filepath.Dir(d); d = filepath.Dir(d) {
		if local := filepath.Join(d, LocalDir); IsNotebook(local) {
			return local, nil
		}
	}
	return "", ErrNoNotebook
}

// storeNotebook returns where folder ref's notebook sits in its owner's
// store; "" when no store serves ref. A notebook that also serves another
// existing folder is a clash, an error: folio never guesses which folder owns
// it.
func (e Env) storeNotebook(ref string) (string, error) {
	store := e.storeFor(ref)
	if !e.isStore(store) {
		return "", nil
	}
	notebook := filepath.Join(store, filepath.Base(ref))
	if others := slices.DeleteFunc(e.folders(notebook), func(folder string) bool { return folder == ref }); len(others) > 0 {
		return "", fmt.Errorf("%s also serves %s: clash, rename all but one (folio check)", notebook, strings.Join(others, " and "))
	}
	return notebook, nil
}

// storeFor returns where the store serving folder ref would sit, "" for none:
// ~/notes/<owner>/notebooks for ~/src/<host>/<owner>/<repo>, nothing for any
// other folder under ~/src or ~/notes, else the notebooks/ beside ref.
func (e Env) storeFor(ref string) string {
	parts := e.homeParts(ref)
	switch {
	case len(parts) == codeDepth && parts[0] == codeRoot:
		return filepath.Join(e.Home, notesRoot, parts[2], StoreDir)
	case len(parts) > 0 && (parts[0] == codeRoot || parts[0] == notesRoot):
		return ""
	}
	return filepath.Join(filepath.Dir(ref), StoreDir)
}

// homeParts splits path's folders below the home folder; nil when path is
// not below it.
func (e Env) homeParts(path string) []string {
	rel, err := filepath.Rel(e.Home, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil
	}
	return strings.Split(rel, string(filepath.Separator))
}

// servedFolder returns the folder a store notebook serves, the inverse of
// storeFor: beside the store, or ~/src/<host>/<owner>/<repo> for a notebook
// in ~/notes/<owner>/notebooks, where host fills the host level.
func (e Env) servedFolder(notebook, host string) string {
	store := filepath.Dir(notebook)
	if !e.isRoleStore(store) {
		return filepath.Join(filepath.Dir(store), filepath.Base(notebook))
	}
	return filepath.Join(e.Home, codeRoot, host, Owner(store), filepath.Base(notebook))
}

// isRoleStore reports whether store sits in the layout by role, in ~/notes.
func (e Env) isRoleStore(store string) bool {
	parts := e.homeParts(store)
	return len(parts) > 0 && parts[0] == notesRoot
}

// folders returns the existing folders a store notebook serves: the one
// beside its store, or every ~/src/<host>/<owner>/<repo> for a notebook in
// ~/notes/<owner>/notebooks. More than one is a clash.
func (e Env) folders(notebook string) []string {
	hosts := []string{""}
	if e.isRoleStore(filepath.Dir(notebook)) {
		hosts = nil
		for _, host := range visibleDirs(filepath.Join(e.Home, codeRoot)) {
			hosts = append(hosts, filepath.Base(host))
		}
	}
	var found []string
	for _, host := range hosts {
		if folder := e.servedFolder(notebook, host); exists(folder) {
			found = append(found, folder)
		}
	}
	return found
}

// missingStore says, for messages, that no store serves folder ref, naming
// where one would sit.
func (e Env) missingStore(ref string) string {
	if store := e.storeFor(ref); store != "" {
		return "no store " + store
	}
	return "no store serves " + ref
}

// HasFolder reports whether a folder a store notebook serves exists on this
// machine (it is no orphan).
func (e Env) HasFolder(notebook string) bool { return len(e.folders(notebook)) > 0 }

// isStore reports whether dir is a store: ~/<host>/<owner>/notebooks or
// ~/notes/<owner>/notebooks holding the store marker.
func (e Env) isStore(dir string) bool {
	return filepath.Base(dir) == StoreDir && len(e.homeParts(dir)) == storeDepth &&
		isFile(filepath.Join(dir, StoreMarker))
}

// enclosingStore returns the store dir lies in, if any.
func (e Env) enclosingStore(dir string) (string, bool) {
	for d := dir; d != filepath.Dir(d); d = filepath.Dir(d) {
		if e.isStore(d) {
			return d, true
		}
	}
	return "", false
}

// Stores lists every store, and the store markers misplaced at a store's
// depth in a folder not named notebooks/. Hidden folders are skipped.
func (e Env) Stores() (stores, misplaced []string) {
	for _, host := range visibleDirs(e.Home) {
		for _, owner := range visibleDirs(host) {
			for _, dir := range visibleDirs(owner) {
				switch marker := filepath.Join(dir, StoreMarker); {
				case !isFile(marker):
				case filepath.Base(dir) == StoreDir:
					stores = append(stores, dir)
				default:
					misplaced = append(misplaced, marker)
				}
			}
		}
	}
	return stores, misplaced
}

// Notebooks lists the notebooks of store: its visible folders holding the
// notebook marker.
func Notebooks(store string) []string {
	var notebooks []string
	for _, dir := range visibleDirs(store) {
		if IsNotebook(dir) {
			notebooks = append(notebooks, dir)
		}
	}
	return notebooks
}

// Owner returns the name of the owner folder a store sits in.
func Owner(store string) string { return filepath.Base(filepath.Dir(store)) }

// visibleDirs lists the folders in dir whose names do not start with a dot.
func visibleDirs(dir string) []string {
	entries, _ := os.ReadDir(dir)
	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			dirs = append(dirs, filepath.Join(dir, entry.Name()))
		}
	}
	return dirs
}

// referenceFolder returns the folder a notebook belongs to for dir: the main
// checkout of the repository dir lies in (so a worktree shares its notebook),
// else dir itself; inRepo tells which.
func referenceFolder(dir string) (ref string, inRepo bool) {
	out, err := gitcmd.Run(dir, "rev-parse", "--path-format=absolute", "--git-common-dir", "--show-toplevel")
	if err != nil {
		return dir, false
	}
	common, top, found := strings.Cut(out, "\n")
	if !found {
		return dir, false
	}
	if filepath.Base(common) == ".git" {
		return physical(filepath.Dir(common)), true
	}
	return physical(top), true // a submodule: its git dir lies in the parent's
}

// IsNotebook reports whether dir holds the notebook marker.
func IsNotebook(dir string) bool { return isFile(filepath.Join(dir, NotebookMarker)) }

// isFile reports whether path is a regular file.
func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// isDir reports whether path is a folder.
func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// exists reports whether anything sits at path (a broken symlink counts).
func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// absolutePath returns path absolute, symlinks resolved.
func absolutePath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return physical(abs), nil
}

// physical resolves symlinks in path; a path that does not exist keeps its
// missing tail under its resolved existing parent.
func physical(path string) string {
	path = filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(physical(parent), filepath.Base(path))
}
