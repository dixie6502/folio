package notebook

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/dixie6502/folio/internal/gitcmd"
)

// CheckOut puts a store notebook in its store's checkout, so git can read and
// write it there: in a sparse store, it adds the notebook to the sparse set.
// storesync.CheckOut is the implementation.
type CheckOut func(notebook string) error

// Move moves folder oldPath to newPath together with its store notebook, and
// returns what it did. When the folder was already moved by hand (oldPath
// gone, newPath present), it moves only the notebook. A local notes/ travels
// inside its folder. A move between hosts in ~/src keeps the notebook, which
// serves both. Nothing moves unless both moves can be done, but in a sparse
// store both notebooks are first added to the checkout.
func (e Env) Move(oldPath, newPath string, checkOut CheckOut) ([]string, error) {
	oldPath, err := absolutePath(oldPath)
	if err != nil {
		return nil, err
	}
	newPath, err = absolutePath(newPath)
	if err != nil {
		return nil, err
	}
	moveFolder := exists(oldPath)
	switch {
	case moveFolder && exists(newPath):
		return nil, fmt.Errorf("%s already exists", newPath)
	case !moveFolder && !exists(newPath):
		return nil, fmt.Errorf("neither %s nor %s exists", oldPath, newPath)
	}

	if store := e.storeFor(oldPath); store != "" && store == e.storeFor(newPath) && filepath.Base(oldPath) == filepath.Base(newPath) {
		// From one host to another in ~/src: the notebook stays where it is.
		if !moveFolder {
			return nil, fmt.Errorf("%s and %s share one notebook: nothing to move", oldPath, newPath)
		}
		if err := move(oldPath, newPath); err != nil {
			return nil, err
		}
		return []string{fmt.Sprintf("moved %s to %s; its notebook stays", oldPath, newPath)}, nil
	}
	oldNotebook, err := e.storeNotebook(oldPath)
	if err != nil {
		return nil, err
	}
	// A tracked notebook absent from disk lies outside a sparse checkout.
	if oldNotebook != "" && !exists(oldNotebook) && isTracked(oldNotebook) {
		if err := checkOut(oldNotebook); err != nil {
			return nil, err
		}
	}
	moveNotebook := oldNotebook != "" && IsNotebook(oldNotebook)
	var newNotebook string
	if moveNotebook {
		if newNotebook, err = e.storeNotebook(newPath); err != nil {
			return nil, err
		}
		if newNotebook == "" {
			return nil, fmt.Errorf("%s for the notebook %s", e.missingStore(newPath), oldNotebook)
		}
		// Checked out first: in a sparse store, a tracked notebook can be
		// absent from disk.
		if err := checkOut(newNotebook); err != nil {
			return nil, err
		}
		if exists(newNotebook) {
			return nil, fmt.Errorf("%s already exists", newNotebook)
		}
	}
	if !moveFolder && !moveNotebook {
		return nil, fmt.Errorf("%s has no notebook to move", oldPath)
	}

	var done []string
	if moveFolder {
		if err := move(oldPath, newPath); err != nil {
			return done, err
		}
		done = append(done, fmt.Sprintf("moved %s to %s", oldPath, newPath))
	}
	if moveNotebook {
		if err := move(oldNotebook, newNotebook); err != nil {
			return done, err
		}
		done = append(done, fmt.Sprintf("moved %s to %s", oldNotebook, newNotebook))
	}
	return done, nil
}

// move moves src to dst: with git mv when src is tracked by the repository
// holding both, so git records a rename; else by renaming, or by copying then
// deleting when the rename crosses file systems.
func move(src, dst string) error {
	if !isDir(filepath.Dir(dst)) {
		return fmt.Errorf("%s does not exist", filepath.Dir(dst))
	}
	if isTracked(src) && sameRepo(src, dst) {
		_, err := gitcmd.Run(filepath.Dir(src), "mv", "--", filepath.Base(src), dst)
		return err
	}
	err := os.Rename(src, dst)
	if errors.Is(err, syscall.EXDEV) {
		if err := copyTree(src, dst); err != nil {
			return err
		}
		return os.RemoveAll(src)
	}
	return err
}

// isTracked reports whether git tracks path or anything under it.
func isTracked(path string) bool {
	_, err := gitcmd.Run(filepath.Dir(path), "ls-files", "--error-unmatch", "--", filepath.Base(path))
	return err == nil
}

// sameRepo reports whether src and dst's parent lie in one repository's work
// tree.
func sameRepo(src, dst string) bool {
	srcTop, err := gitcmd.Run(filepath.Dir(src), "rev-parse", "--show-toplevel")
	if err != nil {
		return false
	}
	dstTop, err := gitcmd.Run(filepath.Dir(dst), "rev-parse", "--show-toplevel")
	return err == nil && srcTop == dstTop
}
