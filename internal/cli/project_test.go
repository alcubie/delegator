package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alcubie/delegator/internal/project"
	"github.com/alcubie/delegator/internal/store"
	"github.com/alcubie/delegator/internal/testfix"
)

var projectResultFields = []string{"id", "name", "path", "default_branch", "archived"}

// globalGitConfig leaves Git without an identity and points the global
// configuration at a file in a temporary directory, holding content. It
// returns the path of that file.
func globalGitConfig(t *testing.T, content string) string {
	t.Helper()
	testfix.WithoutGitIdentity(t)
	path := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", path)
	return path
}

// withOldGit puts a git on the PATH that reports a version older than any
// that Delegator accepts.
func withOldGit(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\necho 'git version 1.7.1 (Apple Git-1)'\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

// registerProjects adds projects to a data directory in the given order, as
// the first ticket of a repository registers one, and returns them in the
// order of their IDs.
func registerProjects(t *testing.T, dataDir string, paths ...string) []store.Project {
	t.Helper()
	s := testfix.OpenStore(t, dataDir)
	for _, path := range paths {
		if _, err := s.ProjectID(path, repoBranch); err != nil {
			t.Fatal(err)
		}
	}
	projects, err := s.Projects()
	if err != nil {
		t.Fatal(err)
	}
	return projects
}

// registerUnsortedProjects registers projects in an order that is not their
// alphabetical order, so a listing left in the order of registration is
// visible, and returns the paths in the order the listing must write them.
func registerUnsortedProjects(t *testing.T, dataDir string) ([]store.Project, []string) {
	t.Helper()
	projects := registerProjects(t, dataDir, "/srv/zulu", "/srv/alpha", "/srv/mike")
	return projects, []string{"/srv/alpha", "/srv/mike", "/srv/zulu"}
}

// projectListResult reads the array that project.list returns through the
// protocol.
func projectListResult(t *testing.T, dataDir, workDir string) []any {
	t.Helper()
	out, err := rpcIn(t, dataDir, workDir, `{"jsonrpc":"2.0","method":"project.list","params":{},"id":1}`)
	if err != nil {
		t.Fatal(err)
	}
	response := rpcObject(t, out)
	if response["error"] != nil {
		t.Fatalf("project.list response = %#v, want a result", response)
	}
	result, ok := response["result"].([]any)
	if !ok {
		t.Fatalf("project.list result = %#v, want an array", response["result"])
	}
	return result
}

// projectPathResult reads the object that an operation naming a project by its
// directory returns through the protocol.
func projectPathResult(t *testing.T, dataDir, workDir, method, dir string) map[string]any {
	t.Helper()
	request := fmt.Sprintf(`{"jsonrpc":"2.0","method":%q,"params":{"args":[%q]},"id":1}`, method, dir)
	out, err := rpcIn(t, dataDir, workDir, request)
	if err != nil {
		t.Fatal(err)
	}
	response := rpcObject(t, out)
	if response["error"] != nil {
		t.Fatalf("%s response = %#v, want a result", method, response)
	}
	result, ok := response["result"].(map[string]any)
	if !ok {
		t.Fatalf("%s result = %#v, want an object", method, response["result"])
	}
	return result
}

func projectAddResult(t *testing.T, dataDir, workDir, dir string) map[string]any {
	t.Helper()
	return projectPathResult(t, dataDir, workDir, "project.add", dir)
}

func projectArchiveResult(t *testing.T, dataDir, workDir, dir string) map[string]any {
	t.Helper()
	return projectPathResult(t, dataDir, workDir, "project.archive", dir)
}

func projectRestoreResult(t *testing.T, dataDir, workDir, dir string) map[string]any {
	t.Helper()
	return projectPathResult(t, dataDir, workDir, "project.restore", dir)
}

// projectRenameResult reads the object that project.rename returns through the
// protocol for the given params.
func projectRenameResult(t *testing.T, dataDir, workDir, params string) map[string]any {
	t.Helper()
	request := fmt.Sprintf(`{"jsonrpc":"2.0","method":"project.rename","params":%s,"id":1}`, params)
	out, err := rpcIn(t, dataDir, workDir, request)
	if err != nil {
		t.Fatal(err)
	}
	response := rpcObject(t, out)
	if response["error"] != nil {
		t.Fatalf("project.rename response = %#v, want a result", response)
	}
	result, ok := response["result"].(map[string]any)
	if !ok {
		t.Fatalf("project.rename result = %#v, want an object", response["result"])
	}
	return result
}

// archivedPaths returns the path of every project that project.list reports as
// archived.
func archivedPaths(t *testing.T, dataDir string) []string {
	t.Helper()
	var paths []string
	for _, value := range projectListResult(t, dataDir, t.TempDir()) {
		row, ok := value.(map[string]any)
		if !ok {
			t.Fatalf("project row = %#v, want an object", value)
		}
		if row["archived"] == true {
			paths = append(paths, fmt.Sprint(row["path"]))
		}
	}
	return paths
}

// listedName reads the name that project.list gives the project at path, so a
// rename is observed through the listing rather than through the database.
func listedName(t *testing.T, dataDir, path string) string {
	t.Helper()
	for _, value := range projectListResult(t, dataDir, t.TempDir()) {
		row, ok := value.(map[string]any)
		if !ok {
			t.Fatalf("project row = %#v, want an object", value)
		}
		if row["path"] != path {
			continue
		}
		name, ok := row["name"].(string)
		if !ok {
			t.Fatalf("project row = %#v, want a name", row)
		}
		return name
	}
	t.Fatalf("project.list holds no project at %s", path)
	return ""
}

// projectIDs maps each registered project to its ID, so a test can assert the
// ID of a row it finds by path.
func projectIDs(projects []store.Project) map[string]int64 {
	ids := map[string]int64{}
	for _, project := range projects {
		ids[project.Path] = project.ID
	}
	return ids
}

func TestProjectListReportsAnInstanceWithNoProjects(t *testing.T) {
	dataDir := t.TempDir()

	out, err := runIn(t, dataDir, t.TempDir(), "project", "list")
	if err != nil {
		t.Fatal(err)
	}
	if want := "No projects are registered.\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

func TestProjectListValueOfAnEmptyInstanceIsAnEmptyArray(t *testing.T) {
	dataDir := t.TempDir()

	if got := projectListResult(t, dataDir, t.TempDir()); len(got) != 0 {
		t.Errorf("project.list result = %#v, want an empty array", got)
	}
	encoded, err := json.Marshal(projectValues(nil))
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != "[]" {
		t.Errorf("encoded value = %s, want []", encoded)
	}
}

func TestProjectListWritesEveryProjectInAlphabeticalOrder(t *testing.T) {
	dataDir := t.TempDir()
	_, want := registerUnsortedProjects(t, dataDir)

	out, err := runIn(t, dataDir, t.TempDir(), "project", "list")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != len(want)+1 || !strings.HasPrefix(lines[0], "NAME") ||
		!strings.Contains(lines[0], "PATH") || !strings.Contains(lines[0], "DEFAULT BRANCH") {
		t.Fatalf("output has no NAME, PATH and DEFAULT BRANCH header:\n%s", out)
	}
	for i, path := range want {
		fields := strings.Fields(lines[i+1])
		if len(fields) != 3 || fields[0] != filepath.Base(path) || fields[1] != path || fields[2] != repoBranch {
			t.Errorf("row %d = %q, want %s, %s and %s", i, lines[i+1], filepath.Base(path), path, repoBranch)
		}
	}
}

func TestProjectListMarksAnArchivedProject(t *testing.T) {
	var out strings.Builder
	writeProjects(&out, []projectJSON{
		{ID: 1, Name: "alpha", Path: "/srv/alpha", DefaultBranch: repoBranch},
		{ID: 2, Name: "zulu", Path: "/srv/zulu", DefaultBranch: repoBranch, Archived: true},
	})

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("output = %q, want a header and two rows", out.String())
	}
	if strings.Contains(lines[1], "archived") {
		t.Errorf("the active row = %q, and it is marked archived", lines[1])
	}
	if !strings.Contains(lines[2], "archived") {
		t.Errorf("the archived row = %q, want it marked archived", lines[2])
	}
}

func TestProjectListValueHoldsEveryFieldInAlphabeticalOrder(t *testing.T) {
	dataDir := t.TempDir()
	projects, want := registerUnsortedProjects(t, dataDir)
	ids := projectIDs(projects)

	result := projectListResult(t, dataDir, t.TempDir())
	if len(result) != len(want) {
		t.Fatalf("project.list result = %#v, want %d projects", result, len(want))
	}
	for i, value := range result {
		row, ok := value.(map[string]any)
		if !ok {
			t.Fatalf("project row = %#v, want an object", value)
		}
		if row["path"] != want[i] || row["id"] != float64(ids[want[i]]) ||
			row["default_branch"] != repoBranch {
			t.Errorf("row %d = %#v, want %s with id %d", i, row, want[i], ids[want[i]])
		}
		if row["name"] != filepath.Base(want[i]) || row["archived"] != false {
			t.Errorf("row %d = %#v, want name %s and archived false", i, row, filepath.Base(want[i]))
		}
	}
}

func TestProjectValueReportsAGivenNameAndAnArchivedProject(t *testing.T) {
	archived := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)

	value := projectValue(store.Project{
		ID: 1, Path: "/srv/alpha", DefaultBranch: repoBranch, Name: "Widget", ArchivedAt: archived,
	})

	if value.Name != "Widget" {
		t.Errorf("name = %q, want the given name Widget", value.Name)
	}
	if !value.Archived {
		t.Errorf("value = %#v, want it archived", value)
	}
}

func TestRPCDiscoverProjectListResultContract(t *testing.T) {
	document := rpcDiscover(t)
	validator := openRPCResultValidator(t, document, "project.list")

	empty := t.TempDir()
	if err := validator.Validate(projectListResult(t, empty, t.TempDir())); err != nil {
		t.Fatalf("empty result does not satisfy the advertised schema: %v", err)
	}

	dataDir := t.TempDir()
	registerUnsortedProjects(t, dataDir)
	result := projectListResult(t, dataDir, t.TempDir())
	if err := validator.Validate(result); err != nil {
		t.Fatalf("project list does not satisfy the advertised schema: %v", err)
	}

	requiredResultFields(t, validator, result, firstResultRow, projectResultFields...)
}

func TestRPCDiscoverPublishesProjectList(t *testing.T) {
	document := rpcDiscover(t)
	method := openRPCMethodNamed(t, document, "project.list")
	if method.Summary == "" || method.Description == "" {
		t.Errorf("project.list method = %#v, want its help text", method)
	}
	for _, param := range method.Params {
		if param.Name == "args" {
			t.Errorf("project.list takes positional arguments: %#v", param)
		}
	}
	for _, advertised := range document.Methods {
		if advertised.Name == "project" {
			t.Error("discovery advertises the project namespace as a method")
		}
	}
}

func TestProjectAddRegistersANewRepositoryAndReturnsItsRecord(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)

	result := projectAddResult(t, dataDir, t.TempDir(), repo)

	rows := projectRows(t, dataDir)
	if len(rows) != 1 {
		t.Fatalf("projects = %v, want one", rows)
	}
	if result["id"] != float64(rows[0].ID) || result["path"] != repo || result["default_branch"] != repoBranch {
		t.Errorf("result = %#v, want id %d, path %q, default_branch %q", result, rows[0].ID, repo, repoBranch)
	}
	if result["name"] != filepath.Base(repo) || result["archived"] != false {
		t.Errorf("result = %#v, want name %q and archived false", result, filepath.Base(repo))
	}
}

func TestProjectAddPrintsThePathAsTextOutput(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)

	out, err := runIn(t, dataDir, t.TempDir(), "project", "add", repo)
	if err != nil {
		t.Fatal(err)
	}
	if want := repo + "\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

func TestProjectAddDefaultsToTheCurrentWorkingDirectory(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)

	out, err := runIn(t, dataDir, repo, "project", "add")
	if err != nil {
		t.Fatal(err)
	}
	if want := repo + "\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

func TestProjectAddIsIdempotentForTheSameRepository(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)

	first := projectAddResult(t, dataDir, t.TempDir(), repo)
	second := projectAddResult(t, dataDir, t.TempDir(), repo)

	if first["id"] != second["id"] {
		t.Errorf("second add id = %#v, want %#v", second["id"], first["id"])
	}
	if rows := projectRows(t, dataDir); len(rows) != 1 {
		t.Errorf("projects = %v, want one", rows)
	}
}

func TestProjectAddFromASubdirectoryResolvesToTheRoot(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	sub := filepath.Join(repo, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	result := projectAddResult(t, dataDir, t.TempDir(), sub)
	if result["path"] != repo {
		t.Errorf("result path = %#v, want the repository root %q", result["path"], repo)
	}
	if rows := projectRows(t, dataDir); len(rows) != 1 || rows[0].Path != repo {
		t.Errorf("projects = %v, want the root %q", rows, repo)
	}
}

func TestProjectAddFromALinkedWorktreeResolvesToThePrimaryCheckout(t *testing.T) {
	dataDir := t.TempDir()
	primary, linked := linkedWorktree(t)

	result := projectAddResult(t, dataDir, t.TempDir(), linked)
	if result["path"] != primary {
		t.Errorf("result path = %#v, want the primary checkout %q", result["path"], primary)
	}
	if rows := projectRows(t, dataDir); len(rows) != 1 || rows[0].Path != primary {
		t.Errorf("projects = %v, want the primary checkout %q", rows, primary)
	}
}

func TestProjectAddRefusesAnOldGitAndMakesNoProject(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	withOldGit(t)

	_, err := runIn(t, dataDir, t.TempDir(), "project", "add", repo)
	if !errors.Is(err, project.ErrGitTooOld) {
		t.Fatalf("err = %v, want %v", err, project.ErrGitTooOld)
	}
	if got := ErrorCode(err); got != codeGitTooOld {
		t.Errorf("code = %d, want %d", got, codeGitTooOld)
	}
	if rows := projectRows(t, dataDir); len(rows) != 0 {
		t.Errorf("projects = %v, want none", rows)
	}
}

func TestProjectAddInitRefusesAnOldGitBeforeItChangesTheFolder(t *testing.T) {
	dir := t.TempDir()
	withOldGit(t)

	_, err := runIn(t, t.TempDir(), t.TempDir(), "project", "add", "--init", dir)
	if !errors.Is(err, project.ErrGitTooOld) {
		t.Fatalf("err = %v, want %v", err, project.ErrGitTooOld)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		t.Error("--init made a repository with an old Git")
	}
}

func TestProjectAddRejectsANonRepository(t *testing.T) {
	dataDir := t.TempDir()
	notARepo := t.TempDir()

	_, err := runIn(t, dataDir, t.TempDir(), "project", "add", notARepo)
	if !errors.Is(err, project.ErrNotARepository) {
		t.Fatalf("err = %v, want %v", err, project.ErrNotARepository)
	}
	if rows := projectRows(t, dataDir); len(rows) != 0 {
		t.Errorf("projects = %v, want none", rows)
	}
}

func TestProjectAddInitRegistersAFolderOutsideVersionControl(t *testing.T) {
	testfix.UseGitIdentity(t)
	dataDir := t.TempDir()
	dir := t.TempDir()

	if _, err := runIn(t, dataDir, t.TempDir(), "project", "add", "--init", dir); err != nil {
		t.Fatal(err)
	}
	if rows := projectRows(t, dataDir); len(rows) != 1 {
		t.Errorf("projects = %v, want one", rows)
	}
	if got := testfix.GitOut(t, dir, "log", "-1", "--format=%s"); got != "Initial commit" {
		t.Errorf("subject = %q", got)
	}
}

func TestProjectAddInitWorksOverRPC(t *testing.T) {
	testfix.UseGitIdentity(t)
	dataDir := t.TempDir()
	dir := t.TempDir()
	request := fmt.Sprintf(`{"jsonrpc":"2.0","method":"project.add","params":{"args":[%q],"init":true},"id":1}`, dir)
	out, err := rpcIn(t, dataDir, t.TempDir(), request)
	if err != nil {
		t.Fatal(err)
	}
	if response := rpcObject(t, out); response["error"] != nil {
		t.Fatalf("response = %#v, want a result", response)
	}
	if got := testfix.GitOut(t, dir, "rev-list", "--count", "HEAD"); got != "1" {
		t.Errorf("commits = %s, want 1", got)
	}
}

func TestProjectAddInitRefusesWithoutAnIdentityWithItsOwnCode(t *testing.T) {
	testfix.WithoutGitIdentity(t)
	dataDir := t.TempDir()
	dir := t.TempDir()

	_, err := runIn(t, dataDir, t.TempDir(), "project", "add", "--init", dir)
	if !errors.Is(err, project.ErrNoGitIdentity) {
		t.Fatalf("err = %v, want %v", err, project.ErrNoGitIdentity)
	}
	if code := ErrorCode(err); code != codeNoGitIdentity || code == codeUnknown {
		t.Errorf("code = %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
		t.Errorf(".git stat err = %v, want not exist", err)
	}
}

func TestProjectAddInitSavesTheGitIdentityGiven(t *testing.T) {
	config := globalGitConfig(t, "")
	dir := t.TempDir()

	if _, err := runIn(t, t.TempDir(), t.TempDir(), "project", "add", "--init",
		"--git-name", "Ada Lovelace", "--git-email", "ada@example.com", dir); err != nil {
		t.Fatal(err)
	}
	if got := testfix.GitOut(t, dir, "log", "-1", "--format=%an <%ae>"); got != "Ada Lovelace <ada@example.com>" {
		t.Errorf("author = %q", got)
	}
	saved := testfix.GitOut(t, dir, "config", "--file", config, "--get-regexp", `^user\.`)
	if !strings.Contains(saved, "user.name Ada Lovelace") || !strings.Contains(saved, "user.email ada@example.com") {
		t.Errorf("global configuration = %q", saved)
	}
}

func TestProjectAddInitKeepsAnIdentityGitHas(t *testing.T) {
	config := globalGitConfig(t, "[user]\n\tname = Grace\n\temail = grace@example.com\n")
	dir := t.TempDir()

	if _, err := runIn(t, t.TempDir(), t.TempDir(), "project", "add", "--init",
		"--git-name", "Ada Lovelace", "--git-email", "ada@example.com", dir); err != nil {
		t.Fatal(err)
	}
	if got := testfix.GitOut(t, dir, "log", "-1", "--format=%an <%ae>"); got != "Grace <grace@example.com>" {
		t.Errorf("author = %q", got)
	}
	if got := testfix.GitOut(t, dir, "config", "--file", config, "user.name"); got != "Grace" {
		t.Errorf("user.name = %q", got)
	}
}

func TestProjectAddInitSavesOnlyTheMissingHalfOfAnIdentity(t *testing.T) {
	config := globalGitConfig(t, "[user]\n\tname = Grace\n")
	dir := t.TempDir()

	if _, err := runIn(t, t.TempDir(), t.TempDir(), "project", "add", "--init",
		"--git-name", "Ada Lovelace", "--git-email", "ada@example.com", dir); err != nil {
		t.Fatal(err)
	}
	if got := testfix.GitOut(t, dir, "config", "--file", config, "user.name"); got != "Grace" {
		t.Errorf("user.name = %q", got)
	}
	if got := testfix.GitOut(t, dir, "config", "--file", config, "user.email"); got != "ada@example.com" {
		t.Errorf("user.email = %q", got)
	}
}

func TestProjectAddInitSavesTheGitIdentityOverRPC(t *testing.T) {
	globalGitConfig(t, "")
	dir := t.TempDir()
	request := fmt.Sprintf(`{"jsonrpc":"2.0","method":"project.add","params":{"args":[%q],"init":true,`+
		`"git-name":"Ada Lovelace","git-email":"ada@example.com"},"id":1}`, dir)
	out, err := rpcIn(t, t.TempDir(), t.TempDir(), request)
	if err != nil {
		t.Fatal(err)
	}
	if response := rpcObject(t, out); response["error"] != nil {
		t.Fatalf("response = %#v, want a result", response)
	}
	if got := testfix.GitOut(t, dir, "log", "-1", "--format=%ae"); got != "ada@example.com" {
		t.Errorf("author email = %q", got)
	}
}

func TestProjectAddRefusesAGitIdentityItCannotUse(t *testing.T) {
	for _, refusal := range []struct {
		name string
		args []string
		err  error
		code int
	}{
		{"a name without an email", []string{"--init", "--git-name", "Ada"},
			errGitIdentityPair, codeGitIdentityPair},
		{"an email without a name", []string{"--init", "--git-email", "ada@example.com"},
			errGitIdentityPair, codeGitIdentityPair},
		{"both without --init", []string{"--git-name", "Ada", "--git-email", "ada@example.com"},
			errGitIdentityNeedsInit, codeGitIdentityNeedsInit},
		{"an empty name", []string{"--init", "--git-name", "", "--git-email", "ada@example.com"},
			errGitIdentityValue, codeGitIdentityValue},
		{"an email of only space", []string{"--init", "--git-name", "Ada", "--git-email", "  "},
			errGitIdentityValue, codeGitIdentityValue},
		{"a name with a line break", []string{"--init", "--git-name", "Ada\nL", "--git-email", "ada@example.com"},
			errGitIdentityValue, codeGitIdentityValue},
		{"an email with a line break", []string{"--init", "--git-name", "Ada", "--git-email", "a@example.com\r"},
			errGitIdentityValue, codeGitIdentityValue},
	} {
		t.Run(refusal.name, func(t *testing.T) {
			config := globalGitConfig(t, "")
			dir := t.TempDir()

			_, err := runIn(t, t.TempDir(), t.TempDir(), append([]string{"project", "add"}, append(refusal.args, dir)...)...)
			if !errors.Is(err, refusal.err) {
				t.Fatalf("err = %v, want %v", err, refusal.err)
			}
			if got := ErrorCode(err); got != refusal.code {
				t.Errorf("code = %d, want %d", got, refusal.code)
			}
			if _, err := os.Stat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
				t.Errorf(".git stat err = %v, want not exist", err)
			}
			if data, _ := os.ReadFile(config); len(data) != 0 {
				t.Errorf("global configuration = %q, want empty", data)
			}
		})
	}
}

func TestProjectAddRejectsAnEmptyRepository(t *testing.T) {
	dataDir := t.TempDir()
	empty := testfix.EmptyRepo(t, repoBranch)

	_, err := runIn(t, dataDir, t.TempDir(), "project", "add", empty)
	if !errors.Is(err, project.ErrNoCommit) {
		t.Fatalf("err = %v, want %v", err, project.ErrNoCommit)
	}
	if rows := projectRows(t, dataDir); len(rows) != 0 {
		t.Errorf("projects = %v, want none", rows)
	}
}

func TestProjectAddRefusesAnArchivedProject(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	registerProjects(t, dataDir, projectPath(t, repo))
	if _, err := runIn(t, dataDir, t.TempDir(), "project", "archive", projectPath(t, repo)); err != nil {
		t.Fatal(err)
	}

	_, err := runIn(t, dataDir, t.TempDir(), "project", "add", repo)

	if !errors.Is(err, errProjectArchived) {
		t.Fatalf("err = %v, want %v", err, errProjectArchived)
	}
	if code := ErrorCode(err); code != codeProjectArchived {
		t.Errorf("error code = %d, want %d", code, codeProjectArchived)
	}
	if message := err.Error(); !strings.Contains(message, projectPath(t, repo)) ||
		!strings.Contains(message, "dg project restore") {
		t.Errorf("err = %q, want the path and dg project restore", message)
	}
	if got := archivedPaths(t, dataDir); !slices.Equal(got, []string{projectPath(t, repo)}) {
		t.Errorf("archived projects = %v, want only %q", got, projectPath(t, repo))
	}
}

func TestProjectAddRefusesAnArchivedProjectWithoutItsRepository(t *testing.T) {
	dataDir := t.TempDir()
	path := archivedGoneProject(t, dataDir)

	_, err := runIn(t, dataDir, t.TempDir(), "project", "add", path)

	if !errors.Is(err, errProjectArchived) {
		t.Fatalf("err = %v, want %v", err, errProjectArchived)
	}
	if code := ErrorCode(err); code != codeProjectArchived {
		t.Errorf("error code = %d, want %d", code, codeProjectArchived)
	}
	if message := err.Error(); !strings.Contains(message, path) ||
		!strings.Contains(message, "dg project restore") {
		t.Errorf("err = %q, want the path and dg project restore", message)
	}
}

func TestProjectAddRegistersTheProjectAgainAfterARestore(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	projects := registerProjects(t, dataDir, projectPath(t, repo))
	if _, err := runIn(t, dataDir, t.TempDir(), "project", "archive", projectPath(t, repo)); err != nil {
		t.Fatal(err)
	}
	if _, err := runIn(t, dataDir, t.TempDir(), "project", "restore", projectPath(t, repo)); err != nil {
		t.Fatal(err)
	}

	result := projectAddResult(t, dataDir, t.TempDir(), repo)

	if result["id"] != float64(projects[0].ID) || result["archived"] != false {
		t.Errorf("result = %#v, want the active project %d", result, projects[0].ID)
	}
}

func TestRPCProjectAddRejectsAMissingPath(t *testing.T) {
	dataDir := t.TempDir()

	out, err := rpcIn(t, dataDir, t.TempDir(), `{"jsonrpc":"2.0","method":"project.add","params":{},"id":1}`)
	if err != nil {
		t.Fatal(err)
	}
	rpcProtocolError(t, out, rpcInvalidParams, "Invalid params")
	if rows := projectRows(t, dataDir); len(rows) != 0 {
		t.Errorf("projects = %v, want none", rows)
	}
}

func TestRPCProjectAddRejectsARelativePath(t *testing.T) {
	dataDir := t.TempDir()

	out, err := rpcIn(t, dataDir, t.TempDir(),
		`{"jsonrpc":"2.0","method":"project.add","params":{"args":["relative/path"]},"id":1}`)
	if err != nil {
		t.Fatal(err)
	}
	rpcProtocolError(t, out, rpcInvalidParams, "Invalid params")
	if rows := projectRows(t, dataDir); len(rows) != 0 {
		t.Errorf("projects = %v, want none", rows)
	}
}

func TestRPCProjectAddUsesACallerSuppliedAbsolutePath(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)

	result := projectAddResult(t, dataDir, t.TempDir(), repo)
	if result["path"] != repo {
		t.Errorf("result path = %#v, want %q", result["path"], repo)
	}
}

func TestRPCDiscoverProjectAddResultContract(t *testing.T) {
	document := rpcDiscover(t)
	validator := openRPCResultValidator(t, document, "project.add")

	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	result := projectAddResult(t, dataDir, t.TempDir(), repo)
	if err := validator.Validate(result); err != nil {
		t.Fatalf("project.add result does not satisfy the advertised schema: %v", err)
	}

	requiredResultFields(t, validator, result, resultObject, projectResultFields...)
}

func TestRPCDiscoverPublishesProjectAdd(t *testing.T) {
	document := rpcDiscover(t)
	method := openRPCMethodNamed(t, document, "project.add")
	if method.Summary == "" || method.Description == "" {
		t.Errorf("project.add method = %#v, want its help text", method)
	}
	for _, advertised := range document.Methods {
		if advertised.Name == "project" {
			t.Error("discovery advertises the project namespace as a method")
		}
	}
}

func TestProjectArchiveMakesProjectListReportItArchived(t *testing.T) {
	dataDir := t.TempDir()
	registerProjects(t, dataDir, "/srv/alpha", "/srv/zulu")

	if _, err := runIn(t, dataDir, t.TempDir(), "project", "archive", "/srv/zulu"); err != nil {
		t.Fatal(err)
	}

	if got := archivedPaths(t, dataDir); !slices.Equal(got, []string{"/srv/zulu"}) {
		t.Errorf("archived projects = %v, want only /srv/zulu", got)
	}
}

func TestProjectArchiveReturnsTheArchivedRecord(t *testing.T) {
	dataDir := t.TempDir()
	projects := registerProjects(t, dataDir, "/srv/alpha")

	result := projectArchiveResult(t, dataDir, t.TempDir(), "/srv/alpha")

	if result["id"] != float64(projects[0].ID) || result["path"] != "/srv/alpha" ||
		result["default_branch"] != repoBranch {
		t.Errorf("result = %#v, want id %d at /srv/alpha on %s", result, projects[0].ID, repoBranch)
	}
	if result["name"] != "alpha" || result["archived"] != true {
		t.Errorf("result = %#v, want name alpha and archived true", result)
	}
}

func TestProjectArchivePrintsThePathAsTextOutput(t *testing.T) {
	dataDir := t.TempDir()
	registerProjects(t, dataDir, "/srv/alpha")

	out, err := runIn(t, dataDir, t.TempDir(), "project", "archive", "/srv/alpha")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "/srv/alpha") {
		t.Errorf("output = %q, and it does not name the project", out)
	}
}

func TestProjectArchiveDefaultsToTheCurrentWorkingDirectory(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	registerProjects(t, dataDir, projectPath(t, repo))

	if _, err := runIn(t, dataDir, repo, "project", "archive"); err != nil {
		t.Fatal(err)
	}

	if got := archivedPaths(t, dataDir); !slices.Equal(got, []string{projectPath(t, repo)}) {
		t.Errorf("archived projects = %v, want only %q", got, projectPath(t, repo))
	}
}

func TestProjectArchiveTakesAPathRelativeToTheWorkingDirectory(t *testing.T) {
	dataDir := t.TempDir()
	parent := t.TempDir()
	registered := filepath.Join(parent, "widget")
	registerProjects(t, dataDir, registered)

	if _, err := runIn(t, dataDir, parent, "project", "archive", "widget"); err != nil {
		t.Fatal(err)
	}

	if got := archivedPaths(t, dataDir); !slices.Equal(got, []string{registered}) {
		t.Errorf("archived projects = %v, want only %q", got, registered)
	}
}

func TestProjectArchiveFindsARegisteredPathWithNoDirectory(t *testing.T) {
	dataDir := t.TempDir()
	gone := filepath.Join(t.TempDir(), "deleted")
	registerProjects(t, dataDir, gone)

	if _, err := runIn(t, dataDir, t.TempDir(), "project", "archive", gone); err != nil {
		t.Fatal(err)
	}

	if got := archivedPaths(t, dataDir); !slices.Equal(got, []string{gone}) {
		t.Errorf("archived projects = %v, want only %q", got, gone)
	}
}

func TestProjectArchiveLeavesTheTicketsOfTheProjectAlone(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	queued, running := twoTickets(t, dataDir, repo)
	if err := testfix.OpenStore(t, dataDir).ChangeStatus(running, store.Running); err != nil {
		t.Fatal(err)
	}

	if _, err := runIn(t, dataDir, t.TempDir(), "project", "archive", projectPath(t, repo)); err != nil {
		t.Fatal(err)
	}

	if status := testfix.ReadTicket(t, dataDir, queued).Status; status != store.Queued {
		t.Errorf("the queued ticket is %q, want %q", status, store.Queued)
	}
	if status := testfix.ReadTicket(t, dataDir, running).Status; status != store.Running {
		t.Errorf("the running ticket is %q, want %q", status, store.Running)
	}
	box := readInboxJSON(t, dataDir, t.TempDir())
	if got := jsonGroupIDs(t, box, "queued"); !slices.Equal(got, []int64{queued}) {
		t.Errorf("the queued group holds %v, want %v", got, []int64{queued})
	}
	if got := jsonGroupIDs(t, box, "running"); !slices.Equal(got, []int64{running}) {
		t.Errorf("the running group holds %v, want %v", got, []int64{running})
	}
}

func TestProjectArchiveOfAnArchivedProjectIsNotAnError(t *testing.T) {
	dataDir := t.TempDir()
	registerProjects(t, dataDir, "/srv/alpha")

	first := projectArchiveResult(t, dataDir, t.TempDir(), "/srv/alpha")
	second := projectArchiveResult(t, dataDir, t.TempDir(), "/srv/alpha")

	if second["archived"] != true || second["id"] != first["id"] {
		t.Errorf("the second archive returned %#v, want %#v", second, first)
	}
}

func TestProjectArchiveRefusesAPathThatIsNotRegistered(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	registerProjects(t, dataDir, projectPath(t, repo))
	sub := filepath.Join(projectPath(t, repo), "sub")

	_, err := runIn(t, dataDir, t.TempDir(), "project", "archive", sub)

	if !errors.Is(err, store.ErrNoProject) {
		t.Fatalf("err = %v, want %v", err, store.ErrNoProject)
	}
	if code := ErrorCode(err); code != codeNoProject {
		t.Errorf("error code = %d, want %d", code, codeNoProject)
	}
	if got := archivedPaths(t, dataDir); got != nil {
		t.Errorf("archived projects = %v, want none", got)
	}
}

func TestRPCProjectArchiveRejectsARelativePath(t *testing.T) {
	dataDir := t.TempDir()
	registerProjects(t, dataDir, "/srv/alpha")

	out, err := rpcIn(t, dataDir, t.TempDir(),
		`{"jsonrpc":"2.0","method":"project.archive","params":{"args":["relative/path"]},"id":1}`)
	if err != nil {
		t.Fatal(err)
	}
	rpcProtocolError(t, out, rpcInvalidParams, "Invalid params")
	if got := archivedPaths(t, dataDir); got != nil {
		t.Errorf("archived projects = %v, want none", got)
	}
}

func TestRPCProjectArchiveRejectsAMissingPath(t *testing.T) {
	dataDir := t.TempDir()
	registerProjects(t, dataDir, "/srv/alpha")

	out, err := rpcIn(t, dataDir, t.TempDir(),
		`{"jsonrpc":"2.0","method":"project.archive","params":{},"id":1}`)
	if err != nil {
		t.Fatal(err)
	}
	rpcProtocolError(t, out, rpcInvalidParams, "Invalid params")
	if got := archivedPaths(t, dataDir); got != nil {
		t.Errorf("archived projects = %v, want none", got)
	}
}

func TestRPCDiscoverProjectArchiveResultContract(t *testing.T) {
	document := rpcDiscover(t)
	validator := openRPCResultValidator(t, document, "project.archive")

	dataDir := t.TempDir()
	registerProjects(t, dataDir, "/srv/alpha")
	result := projectArchiveResult(t, dataDir, t.TempDir(), "/srv/alpha")
	if err := validator.Validate(result); err != nil {
		t.Fatalf("project.archive result does not satisfy the advertised schema: %v", err)
	}

	requiredResultFields(t, validator, result, resultObject, projectResultFields...)
}

func TestProjectRenameChangesTheNameOfTheListedProject(t *testing.T) {
	dataDir := t.TempDir()
	registerProjects(t, dataDir, "/srv/sleep/backend")

	out, err := runIn(t, dataDir, t.TempDir(), "project", "rename", "Sleep backend",
		"--project", "/srv/sleep/backend")
	if err != nil {
		t.Fatal(err)
	}
	if want := "Sleep backend\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	if got := listedName(t, dataDir, "/srv/sleep/backend"); got != "Sleep backend" {
		t.Errorf("name = %q, want Sleep backend", got)
	}
}

func TestProjectRenameClearsTheNameBackToTheFolderName(t *testing.T) {
	dataDir := t.TempDir()
	registerProjects(t, dataDir, "/srv/sleep/backend")
	if _, err := runIn(t, dataDir, t.TempDir(), "project", "rename", "Sleep backend",
		"--project", "/srv/sleep/backend"); err != nil {
		t.Fatal(err)
	}

	out, err := runIn(t, dataDir, t.TempDir(), "project", "rename", "--clear",
		"--project", "/srv/sleep/backend")
	if err != nil {
		t.Fatal(err)
	}
	if want := "backend\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	if got := listedName(t, dataDir, "/srv/sleep/backend"); got != "backend" {
		t.Errorf("name = %q, want the folder name backend", got)
	}
}

// The path matches one project and not every project whose path begins with
// it, so renaming /srv/sleep/backend leaves /srv/sleep/backend-api alone.
func TestProjectRenameNamesOnlyTheProjectAtThePath(t *testing.T) {
	dataDir := t.TempDir()
	registerProjects(t, dataDir, "/srv/sleep/backend", "/srv/sleep/backend-api")

	if _, err := runIn(t, dataDir, t.TempDir(), "project", "rename", "Sleep backend",
		"--project", "/srv/sleep/backend"); err != nil {
		t.Fatal(err)
	}
	if got := listedName(t, dataDir, "/srv/sleep/backend-api"); got != "backend-api" {
		t.Errorf("name of the sibling = %q, want the folder name backend-api", got)
	}
}

// The directory of --project matches a registered path and nothing below it,
// because dg project add registers the root of a repository.
func TestProjectRenameDoesNotMatchASubdirectoryOfTheProject(t *testing.T) {
	dataDir := t.TempDir()
	registerProjects(t, dataDir, "/srv/sleep/backend")

	_, err := runIn(t, dataDir, t.TempDir(), "project", "rename", "Sleep backend",
		"--project", "/srv/sleep/backend/internal")
	if !errors.Is(err, store.ErrNoProject) {
		t.Fatalf("err = %v, want %v", err, store.ErrNoProject)
	}
	if got := listedName(t, dataDir, "/srv/sleep/backend"); got != "backend" {
		t.Errorf("name = %q, and a subdirectory renamed the project", got)
	}
}

func TestProjectRenameNamesAProjectWhoseDirectoryIsGone(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	if _, err := runIn(t, dataDir, repo, "project", "add"); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(repo); err != nil {
		t.Fatal(err)
	}

	if _, err := runIn(t, dataDir, t.TempDir(), "project", "rename", "Widget", "--project", repo); err != nil {
		t.Fatal(err)
	}
	if got := listedName(t, dataDir, repo); got != "Widget" {
		t.Errorf("name = %q, want Widget", got)
	}
}

func TestProjectRenameDefaultsToTheWorkingDirectory(t *testing.T) {
	dataDir := t.TempDir()
	workDir := t.TempDir()
	registerProjects(t, dataDir, workDir)

	if _, err := runIn(t, dataDir, workDir, "project", "rename", "Widget"); err != nil {
		t.Fatal(err)
	}
	if got := listedName(t, dataDir, workDir); got != "Widget" {
		t.Errorf("name = %q, want Widget", got)
	}
}

// A relative --project resolves against the working directory of the command,
// as the relative directory of every other command does.
func TestProjectRenameResolvesARelativeProjectDirectory(t *testing.T) {
	dataDir := t.TempDir()
	parent := t.TempDir()
	registered := filepath.Join(parent, "backend")
	registerProjects(t, dataDir, registered)

	if _, err := runIn(t, dataDir, parent, "project", "rename", "Widget", "--project", "backend"); err != nil {
		t.Fatal(err)
	}
	if got := listedName(t, dataDir, registered); got != "Widget" {
		t.Errorf("name = %q, want Widget", got)
	}
}

func TestProjectRenameTrimsTheName(t *testing.T) {
	dataDir := t.TempDir()
	registerProjects(t, dataDir, "/srv/sleep/backend")

	if _, err := runIn(t, dataDir, t.TempDir(), "project", "rename", "  Sleep backend  ",
		"--project", "/srv/sleep/backend"); err != nil {
		t.Fatal(err)
	}
	if got := listedName(t, dataDir, "/srv/sleep/backend"); got != "Sleep backend" {
		t.Errorf("name = %q, want it trimmed to Sleep backend", got)
	}
}

// A person who names two projects the same has a reason the command cannot
// know, so a duplicate is stored rather than refused.
func TestProjectRenameAllowsTwoProjectsTheSameName(t *testing.T) {
	dataDir := t.TempDir()
	registerProjects(t, dataDir, "/srv/health/backend", "/srv/sleep/backend")

	for _, path := range []string{"/srv/health/backend", "/srv/sleep/backend"} {
		if _, err := runIn(t, dataDir, t.TempDir(), "project", "rename", "Backend", "--project", path); err != nil {
			t.Fatalf("renaming %s: %v", path, err)
		}
	}
	for _, path := range []string{"/srv/health/backend", "/srv/sleep/backend"} {
		if got := listedName(t, dataDir, path); got != "Backend" {
			t.Errorf("name of %s = %q, want Backend", path, got)
		}
	}
}

func TestProjectRenameRefusesWhatItCannotStore(t *testing.T) {
	for _, refusal := range []struct {
		name string
		args []string
		err  error
		code int
	}{
		{"an unregistered path", []string{"Backend", "--project", "/srv/elsewhere"},
			store.ErrNoProject, codeNoProject},
		{"a name of only space", []string{"   ", "--project", "/srv/sleep/backend"},
			errNoProjectName, codeNoProjectName},
		{"no name and no --clear", []string{"--project", "/srv/sleep/backend"},
			errNoProjectName, codeNoProjectName},
		{"a name holding a line break", []string{"Sleep\nbackend", "--project", "/srv/sleep/backend"},
			errProjectNameLineBreak, codeProjectNameLineBreak},
		{"a name and --clear together", []string{"Backend", "--clear", "--project", "/srv/sleep/backend"},
			errProjectNameAndClear, codeProjectNameAndClear},
	} {
		t.Run(refusal.name, func(t *testing.T) {
			dataDir := t.TempDir()
			registerProjects(t, dataDir, "/srv/sleep/backend")

			_, err := runIn(t, dataDir, t.TempDir(), append([]string{"project", "rename"}, refusal.args...)...)
			if !errors.Is(err, refusal.err) {
				t.Fatalf("err = %v, want %v", err, refusal.err)
			}
			if got := ErrorCode(err); got != refusal.code {
				t.Errorf("code = %d, want %d", got, refusal.code)
			}
			if got := listedName(t, dataDir, "/srv/sleep/backend"); got != "backend" {
				t.Errorf("name = %q, and the refused rename changed it", got)
			}
		})
	}
}

func TestRPCDiscoverProjectRenameResultContract(t *testing.T) {
	document := rpcDiscover(t)
	validator := openRPCResultValidator(t, document, "project.rename")

	dataDir := t.TempDir()
	registerProjects(t, dataDir, "/srv/sleep/backend")
	result := projectRenameResult(t, dataDir, t.TempDir(),
		`{"args":["Sleep backend"],"project":"/srv/sleep/backend"}`)
	if result["name"] != "Sleep backend" || result["path"] != "/srv/sleep/backend" {
		t.Errorf("result = %#v, want Sleep backend at /srv/sleep/backend", result)
	}
	if err := validator.Validate(result); err != nil {
		t.Fatalf("project.rename result does not satisfy the advertised schema: %v", err)
	}

	requiredResultFields(t, validator, result, resultObject, projectResultFields...)
}

func TestRPCDiscoverPublishesProjectArchive(t *testing.T) {
	document := rpcDiscover(t)
	method := openRPCMethodNamed(t, document, "project.archive")
	if method.Summary == "" || method.Description == "" {
		t.Errorf("project.archive method = %#v, want its help text", method)
	}
}

func TestRPCProjectRenameReportsTheCodeOfAnUnregisteredPath(t *testing.T) {
	dataDir := t.TempDir()

	out, err := rpcIn(t, dataDir, t.TempDir(),
		`{"jsonrpc":"2.0","method":"project.rename","params":{"args":["Backend"],"project":"/srv/elsewhere"},"id":1}`)
	if err != nil {
		t.Fatal(err)
	}
	response := rpcObject(t, out)
	failure, ok := response["error"].(map[string]any)
	if !ok || failure["code"] != float64(codeNoProject) {
		t.Errorf("response = %#v, want error code %d", response, codeNoProject)
	}
}

func TestRPCDiscoverPublishesProjectRename(t *testing.T) {
	document := rpcDiscover(t)
	method := openRPCMethodNamed(t, document, "project.rename")
	if method.Summary == "" || method.Description == "" {
		t.Errorf("project.rename method = %#v, want its help text", method)
	}
}

func TestProjectRestoreMakesProjectListReportItActive(t *testing.T) {
	dataDir := t.TempDir()
	registerProjects(t, dataDir, "/srv/alpha", "/srv/zulu")
	if _, err := runIn(t, dataDir, t.TempDir(), "project", "archive", "/srv/zulu"); err != nil {
		t.Fatal(err)
	}

	if _, err := runIn(t, dataDir, t.TempDir(), "project", "restore", "/srv/zulu"); err != nil {
		t.Fatal(err)
	}

	if got := archivedPaths(t, dataDir); got != nil {
		t.Errorf("archived projects = %v, want none", got)
	}
}

func TestProjectRestoreReturnsTheRestoredRecord(t *testing.T) {
	dataDir := t.TempDir()
	projects := registerProjects(t, dataDir, "/srv/alpha")
	projectArchiveResult(t, dataDir, t.TempDir(), "/srv/alpha")

	result := projectRestoreResult(t, dataDir, t.TempDir(), "/srv/alpha")

	if result["id"] != float64(projects[0].ID) || result["path"] != "/srv/alpha" ||
		result["default_branch"] != repoBranch {
		t.Errorf("result = %#v, want id %d at /srv/alpha on %s", result, projects[0].ID, repoBranch)
	}
	if result["name"] != "alpha" || result["archived"] != false {
		t.Errorf("result = %#v, want name alpha and archived false", result)
	}
}

func TestProjectRestorePrintsThePathAsTextOutput(t *testing.T) {
	dataDir := t.TempDir()
	registerProjects(t, dataDir, "/srv/alpha")

	out, err := runIn(t, dataDir, t.TempDir(), "project", "restore", "/srv/alpha")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "/srv/alpha") {
		t.Errorf("output = %q, and it does not name the project", out)
	}
}

func TestProjectRestoreDefaultsToTheCurrentWorkingDirectory(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	registerProjects(t, dataDir, projectPath(t, repo))
	if _, err := runIn(t, dataDir, repo, "project", "archive"); err != nil {
		t.Fatal(err)
	}

	if _, err := runIn(t, dataDir, repo, "project", "restore"); err != nil {
		t.Fatal(err)
	}

	if got := archivedPaths(t, dataDir); got != nil {
		t.Errorf("archived projects = %v, want none", got)
	}
}

func TestProjectRestoreTakesAPathRelativeToTheWorkingDirectory(t *testing.T) {
	dataDir := t.TempDir()
	parent := t.TempDir()
	registered := filepath.Join(parent, "widget")
	registerProjects(t, dataDir, registered)
	if _, err := runIn(t, dataDir, t.TempDir(), "project", "archive", registered); err != nil {
		t.Fatal(err)
	}

	if _, err := runIn(t, dataDir, parent, "project", "restore", "widget"); err != nil {
		t.Fatal(err)
	}

	if got := archivedPaths(t, dataDir); got != nil {
		t.Errorf("archived projects = %v, want none", got)
	}
}

func TestProjectRestoreFindsARegisteredPathWithNoDirectory(t *testing.T) {
	dataDir := t.TempDir()
	gone := filepath.Join(t.TempDir(), "deleted")
	registerProjects(t, dataDir, gone)
	if _, err := runIn(t, dataDir, t.TempDir(), "project", "archive", gone); err != nil {
		t.Fatal(err)
	}

	if _, err := runIn(t, dataDir, t.TempDir(), "project", "restore", gone); err != nil {
		t.Fatal(err)
	}

	if got := archivedPaths(t, dataDir); got != nil {
		t.Errorf("archived projects = %v, want none", got)
	}
}

func TestProjectRestoreOfAnActiveProjectChangesNothing(t *testing.T) {
	dataDir := t.TempDir()
	projects := registerProjects(t, dataDir, "/srv/alpha", "/srv/zulu")
	if _, err := runIn(t, dataDir, t.TempDir(), "project", "archive", "/srv/zulu"); err != nil {
		t.Fatal(err)
	}

	result := projectRestoreResult(t, dataDir, t.TempDir(), "/srv/alpha")

	if result["id"] != float64(projectIDs(projects)["/srv/alpha"]) || result["archived"] != false {
		t.Errorf("result = %#v, want the active /srv/alpha", result)
	}
	if got := archivedPaths(t, dataDir); !slices.Equal(got, []string{"/srv/zulu"}) {
		t.Errorf("archived projects = %v, want only /srv/zulu", got)
	}
}

func TestProjectRestoreRefusesAPathThatIsNotRegistered(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	registerProjects(t, dataDir, projectPath(t, repo))
	if _, err := runIn(t, dataDir, t.TempDir(), "project", "archive", projectPath(t, repo)); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(projectPath(t, repo), "sub")

	_, err := runIn(t, dataDir, t.TempDir(), "project", "restore", sub)

	if !errors.Is(err, store.ErrNoProject) {
		t.Fatalf("err = %v, want %v", err, store.ErrNoProject)
	}
	if code := ErrorCode(err); code != codeNoProject {
		t.Errorf("error code = %d, want %d", code, codeNoProject)
	}
	if got := archivedPaths(t, dataDir); !slices.Equal(got, []string{projectPath(t, repo)}) {
		t.Errorf("archived projects = %v, want only %q", got, projectPath(t, repo))
	}
}

func TestRPCProjectRestoreRejectsARelativePath(t *testing.T) {
	dataDir := t.TempDir()
	registerProjects(t, dataDir, "/srv/alpha")
	projectArchiveResult(t, dataDir, t.TempDir(), "/srv/alpha")

	out, err := rpcIn(t, dataDir, t.TempDir(),
		`{"jsonrpc":"2.0","method":"project.restore","params":{"args":["relative/path"]},"id":1}`)
	if err != nil {
		t.Fatal(err)
	}
	rpcProtocolError(t, out, rpcInvalidParams, "Invalid params")
	if got := archivedPaths(t, dataDir); !slices.Equal(got, []string{"/srv/alpha"}) {
		t.Errorf("archived projects = %v, want only /srv/alpha", got)
	}
}

func TestRPCProjectRestoreRejectsAMissingPath(t *testing.T) {
	dataDir := t.TempDir()
	registerProjects(t, dataDir, "/srv/alpha")
	projectArchiveResult(t, dataDir, t.TempDir(), "/srv/alpha")

	out, err := rpcIn(t, dataDir, t.TempDir(),
		`{"jsonrpc":"2.0","method":"project.restore","params":{},"id":1}`)
	if err != nil {
		t.Fatal(err)
	}
	rpcProtocolError(t, out, rpcInvalidParams, "Invalid params")
	if got := archivedPaths(t, dataDir); !slices.Equal(got, []string{"/srv/alpha"}) {
		t.Errorf("archived projects = %v, want only /srv/alpha", got)
	}
}

func TestRPCDiscoverProjectRestoreResultContract(t *testing.T) {
	document := rpcDiscover(t)
	validator := openRPCResultValidator(t, document, "project.restore")

	dataDir := t.TempDir()
	registerProjects(t, dataDir, "/srv/alpha")
	result := projectRestoreResult(t, dataDir, t.TempDir(), "/srv/alpha")
	if err := validator.Validate(result); err != nil {
		t.Fatalf("project.restore result does not satisfy the advertised schema: %v", err)
	}

	requiredResultFields(t, validator, result, resultObject, projectResultFields...)
}

func TestRPCDiscoverPublishesProjectRestore(t *testing.T) {
	document := rpcDiscover(t)
	method := openRPCMethodNamed(t, document, "project.restore")
	if method.Summary == "" || method.Description == "" {
		t.Errorf("project.restore method = %#v, want its help text", method)
	}
}

func TestProjectAddDryRunListsTheStepsAndChangesNothing(t *testing.T) {
	globalGitConfig(t, "")
	dir := t.TempDir()

	out, err := runIn(t, t.TempDir(), t.TempDir(), "project", "add", "--init", "--dry-run",
		"--git-name", "Ada Lovelace", "--git-email", "ada@example.com", dir)
	if err != nil {
		t.Fatal(err)
	}
	want := "git config --global user.name 'Ada Lovelace'\n" +
		"git config --global user.email ada@example.com\n" +
		"git init\ngit add --all\ngit commit --allow-empty --message 'Initial commit'\n"
	if out != want {
		t.Errorf("out = %q, want %q", out, want)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
		t.Errorf(".git stat err = %v, want not exist", err)
	}
}

func TestProjectAddDryRunListsNothingForARepositoryWithACommit(t *testing.T) {
	dir := testfix.Repo(t, "main")

	out, err := runIn(t, t.TempDir(), t.TempDir(), "project", "add", "--init", "--dry-run", dir)
	if err != nil {
		t.Fatal(err)
	}
	if out != "" {
		t.Errorf("out = %q, want nothing", out)
	}
}

func TestProjectAddDryRunGoesWithInit(t *testing.T) {
	_, err := runIn(t, t.TempDir(), t.TempDir(), "project", "add", "--dry-run", t.TempDir())
	if !errors.Is(err, errDryRunNeedsInit) {
		t.Errorf("err = %v, want %v", err, errDryRunNeedsInit)
	}
}

func TestProjectAddDryRunOverRPC(t *testing.T) {
	globalGitConfig(t, "[user]\n\tname = Grace\n\temail = grace@example.com\n")
	dir := t.TempDir()
	request := fmt.Sprintf(
		`{"jsonrpc":"2.0","method":"project.add","params":{"args":[%q],"init":true,"dry-run":true},"id":1}`, dir)
	out, err := rpcIn(t, t.TempDir(), t.TempDir(), request)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := rpcObject(t, out)["result"].([]any)
	if len(got) != 3 || got[0] != "git init" {
		t.Errorf("result = %#v", got)
	}
}
