package notebook

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Tests of the layout by role: code in ~/src/<host>/<owner>/<repo>, stores in
// ~/notes/<owner>/notebooks. The other tests cover the layout beside the code.

func TestRoleLayoutFindAndInit(t *testing.T) {
	env := newTestEnv(t)
	storeDir := store(t, filepath.Join(env.Home, notesRoot, "owner"))
	project := repo(t, filepath.Join(env.Home, codeRoot, "GitHub", "owner", "project"))
	want := filepath.Join(storeDir, "project")

	got, err := env.Init(project, false, nil)
	wantPath(t, got, err, want)
	got, err = env.Find(mkdir(t, filepath.Join(project, "deep")))
	wantPath(t, got, err, want)
	worktree := filepath.Join(env.Home, "elsewhere", "feature")
	run(t, project, "git", "worktree", "add", "-q", "-b", "feature", worktree)
	got, err = env.Find(worktree)
	wantPath(t, got, err, want)
	if stores, _ := env.Stores(); !slices.Equal(stores, []string{storeDir}) {
		t.Fatalf("got stores %q, want [%s]", stores, storeDir)
	}
}

func TestRoleLayoutWithoutAStore(t *testing.T) {
	env := newTestEnv(t)
	store(t, filepath.Join(env.Home, codeRoot, "GitHub", "owner")) // beside the code: too deep under ~/src
	project := repo(t, filepath.Join(env.Home, codeRoot, "GitHub", "owner", "project"))

	_, err := env.Init(project, false, nil)
	wantError(t, err, "no store "+filepath.Join(env.Home, notesRoot, "owner", StoreDir))

	store(t, filepath.Join(env.Home, notesRoot, "owner"))
	beside := mkdir(t, filepath.Join(env.Home, notesRoot, "owner", "topic")) // no project under ~/notes
	_, err = env.Init(beside, false, nil)
	wantError(t, err, "no store serves "+beside)
}

func TestRoleLayoutCheck(t *testing.T) {
	env := newTestEnv(t)
	storeDir := store(t, filepath.Join(env.Home, notesRoot, "owner"))
	notebookAt(t, filepath.Join(storeDir, "here"))
	notebookAt(t, filepath.Join(storeDir, "gone"))
	notebookAt(t, filepath.Join(storeDir, "twice"))
	mkdir(t, filepath.Join(env.Home, codeRoot, "GitHub", "owner", "here"))
	github := mkdir(t, filepath.Join(env.Home, codeRoot, "GitHub", "owner", "twice"))
	forgejo := mkdir(t, filepath.Join(env.Home, codeRoot, "Forgejo", "owner", "twice"))

	problems := env.Check()
	got := strings.Join(problems, "\n")
	for _, want := range []string{
		"gone: orphan",
		"folio forget " + filepath.Join(env.Home, codeRoot, "<host>", "owner", "gone"),
		"twice: clash, one notebook serves " + forgejo + " and " + github,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("report lacks %q:\n%s", want, got)
		}
	}
	if len(problems) != 2 {
		t.Errorf("want 2 problems, got %q", problems)
	}
	if !env.HasFolder(filepath.Join(storeDir, "here")) || env.HasFolder(filepath.Join(storeDir, "gone")) {
		t.Error("HasFolder: want here served and gone orphan")
	}
}

func TestRoleLayoutMove(t *testing.T) {
	env := newTestEnv(t)
	storeDir := store(t, filepath.Join(env.Home, notesRoot, "owner"))
	oldNotebook := notebookAt(t, filepath.Join(storeDir, "old"))
	owner := filepath.Join(env.Home, codeRoot, "GitHub", "owner")
	oldPath := mkdir(t, filepath.Join(owner, "old"))

	if _, err := env.Move(oldPath, filepath.Join(owner, "new"), outsideSparseStores); err != nil {
		t.Fatal(err)
	}
	if !IsNotebook(filepath.Join(storeDir, "new")) || exists(oldNotebook) {
		t.Fatal("the notebook did not follow its folder")
	}
}

func TestRoleLayoutMoveBetweenHosts(t *testing.T) {
	env := newTestEnv(t)
	notebook := notebookAt(t, filepath.Join(store(t, filepath.Join(env.Home, notesRoot, "owner")), "project"))
	github := mkdir(t, filepath.Join(env.Home, codeRoot, "GitHub", "owner", "project"))
	forgejo := filepath.Join(env.Home, codeRoot, "Forgejo", "owner", "project")
	mkdir(t, filepath.Dir(forgejo))

	if _, err := env.Move(github, forgejo, outsideSparseStores); err != nil {
		t.Fatal(err)
	}
	if !isDir(forgejo) || exists(github) || !IsNotebook(notebook) {
		t.Fatal("want the folder moved and the notebook kept")
	}
	got, err := env.Find(forgejo)
	wantPath(t, got, err, notebook)
	_, err = env.Move(github, forgejo, outsideSparseStores)
	wantError(t, err, "nothing to move")
}

func TestRoleLayoutRefusesAClash(t *testing.T) {
	env := newTestEnv(t)
	notebook := notebookAt(t, filepath.Join(store(t, filepath.Join(env.Home, notesRoot, "owner")), "project"))
	github := mkdir(t, filepath.Join(env.Home, codeRoot, "GitHub", "owner", "project"))
	forgejo := mkdir(t, filepath.Join(env.Home, codeRoot, "Forgejo", "owner", "project"))

	_, err := env.Find(github)
	wantError(t, err, "also serves "+forgejo+": clash")
	_, err = env.Init(forgejo, false, nil)
	wantError(t, err, "also serves "+github+": clash")
	_, err = env.Move(github, filepath.Join(filepath.Dir(github), "renamed"), outsideSparseStores)
	wantError(t, err, "also serves "+forgejo+": clash")
	mkdir(t, filepath.Join(env.Home, "attic"))
	run(t, env.Home, "mv", github, filepath.Join(env.Home, "attic", "project"))
	_, err = env.Forget(github, yes)
	wantError(t, err, "also serves "+forgejo)
	if !IsNotebook(notebook) {
		t.Fatal("a refused move or forget changed the notebook")
	}
}
