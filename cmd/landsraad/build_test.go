package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/landsraadhq/landsraad/internal/catalog"
	"github.com/landsraadhq/landsraad/internal/diag"
	"github.com/landsraadhq/landsraad/internal/emit"
	"github.com/landsraadhq/landsraad/internal/fetch"
	"github.com/landsraadhq/landsraad/internal/render"
	"github.com/landsraadhq/landsraad/internal/scorecard"
)

var buildNow = time.Date(2026, 9, 9, 12, 0, 0, 0, time.UTC)

func buildOpts() BuildOptions {
	return BuildOptions{
		Now:      buildNow,
		LastEdit: noLastEdit(),
		Version:  "v0.3.0-test",
		Mermaid:  render.Mermaid{Src: render.DefaultMermaidSrc, Integrity: render.DefaultMermaidIntegrity},
	}
}

// buildFS is a minimal, valid single-repo catalog.
func buildFS() fstest.MapFS {
	return fstest.MapFS{
		"repos.yaml": {Data: []byte(
			"repos:\n  - url: https://github.com/org/monorepo\n    paths: [services/*]\n")},
		"teams.yaml": {Data: []byte(
			"teams:\n  - name: team-payments\n    members: [alice]\n    slack: \"#pay\"\n    pagerduty: PAY\n")},
		"services/ledger-api/service.yaml": {Data: []byte(
			"apiVersion: landsraad/v1\nkind: Service\nmetadata:\n  name: ledger-api\n" +
				"  owner: team-payments\n  tier: 1\n  lifecycle: production\nspec:\n" +
				"  path: services/ledger-api\n")},
	}
}

// goodFixtureFS is a valid single-repository catalog: the fixture every
// other test in this file already builds via buildFS. Named goodFixtureFS
// because that is what the Task 13 brief's workspace-shaped tests call it.
func goodFixtureFS(t *testing.T) fs.FS {
	t.Helper()
	return buildFS()
}

// buildWorkspace wraps a single filesystem as a one-repository workspace,
// the way openRepos would if fsys's repos.yaml named only the entry it is
// standing in. It exists so the tests that predate Task 12's workspace type
// do not each have to construct one by hand.
func buildWorkspace(t *testing.T, fsys fs.FS) *workspace {
	t.Helper()
	var c diag.Collector
	name := localRepoName(fsys)
	patterns, _ := patternsFor(fsys, &c)
	return &workspace{
		sources:  catalog.Sources{name: fsys},
		patterns: map[string][]string{name: patterns},
		local:    name,
	}
}

func buildSiteMap(t *testing.T, fsys fs.FS, opts BuildOptions) (map[string][]byte, int, string) {
	t.Helper()
	var errOut bytes.Buffer
	files, code := Build(fsys, buildWorkspace(t, fsys), &errOut, opts)
	out := map[string][]byte{}
	for _, f := range files {
		out[f.Path] = f.Data
	}
	return out, code, errOut.String()
}

func TestBuildRendersACleanCatalog(t *testing.T) {
	files, code, errOut := buildSiteMap(t, buildFS(), buildOpts())
	if code != exitOK {
		t.Fatalf("exit = %d, want %d; stderr:\n%s", code, exitOK, errOut)
	}
	if _, ok := files["index.html"]; !ok {
		t.Error("no index.html")
	}
	if !strings.Contains(errOut, "ok: ") {
		t.Errorf("expected an ok summary on stderr, got:\n%s", errOut)
	}
}

// A portal generated from a broken catalog publishes the broken state as if
// it were the truth. gen already refuses for the same reason.
func TestBuildRefusesABrokenCatalog(t *testing.T) {
	fsys := buildFS()
	fsys["services/ledger-api/service.yaml"] = &fstest.MapFile{Data: []byte(
		"apiVersion: landsraad/v1\nkind: Service\nmetadata:\n  name: ledger-api\n" +
			"  owner: team-ghost\n  tier: 1\n  lifecycle: production\nspec:\n" +
			"  path: services/ledger-api\n")}

	files, code, errOut := buildSiteMap(t, fsys, buildOpts())
	if code != exitValidation {
		t.Fatalf("exit = %d, want %d", code, exitValidation)
	}
	if len(files) != 0 {
		t.Errorf("a refused build must render nothing, got %d files", len(files))
	}
	want := "refusing to build a portal from a catalog with errors; it would publish the broken state as if it were the truth\n"
	if !strings.HasSuffix(errOut, want) {
		t.Errorf("stderr:\n%s\nmust end with:\n%s", errOut, want)
	}
}

// Spec §7.1: under build, a dangling reference is a hard failure. validate
// records it and moves on, because the target may live in another repo.
func TestBuildFailsOnADanglingReference(t *testing.T) {
	fsys := buildFS()
	fsys["services/ledger-api/service.yaml"] = &fstest.MapFile{Data: []byte(
		"apiVersion: landsraad/v1\nkind: Service\nmetadata:\n  name: ledger-api\n" +
			"  owner: team-payments\n  tier: 1\n  lifecycle: production\nspec:\n" +
			"  path: services/ledger-api\n  dependsOn: [topic:nowhere]\n")}

	_, code, _ := buildSiteMap(t, fsys, buildOpts())
	if code != exitValidation {
		t.Errorf("exit = %d, want %d for a dangling ref under FullCatalog", code, exitValidation)
	}
}

func TestBuildPassesTheFrozenClockThrough(t *testing.T) {
	files, _, _ := buildSiteMap(t, buildFS(), buildOpts())
	if !strings.Contains(string(files["index.html"]), "2026-09-09 12:00 UTC") {
		t.Error("the page footer must carry the injected build time, not time.Now()")
	}
}

// unreadableFS makes one path fail to read while every other path behaves.
//
// fstest.MapFS implements ReadFile directly, and it never checks permission
// bits, so a MapFile with Mode: 0 reads back cleanly — the failure path a test
// wanted would simply not run. Overriding ReadFile is the only way to get a
// real error out of it. (internal/render's docs_test.go carries the same
// wrapper and the same note, for the same reason.)
type unreadableFS struct {
	fstest.MapFS
	path string
}

func (u unreadableFS) ReadFile(name string) ([]byte, error) {
	if name == u.path {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
	}
	return u.MapFS.ReadFile(name)
}

// A history file that exists and cannot be read is a third answer, distinct
// from no history file at all. Discarding the error rendered "No history yet.
// Run `landsraad score --history` in CI to start recording one" — advice about
// a job the reader has already set up, for a file sitting right there.
func TestBuildReportsAnUnreadableHistoryFileRatherThanCallingItAbsent(t *testing.T) {
	base := buildFS()
	base[scorecard.HistoryPath] = &fstest.MapFile{Data: []byte("date,ref,tier,owner,passed,applicable,score\n")}
	fsys := unreadableFS{MapFS: base, path: scorecard.HistoryPath}

	files, code, errOut := buildSiteMap(t, fsys, buildOpts())
	if code != exitOK {
		t.Fatalf("an unreadable history must not fail the build, got exit %d:\n%s", code, errOut)
	}

	wantDiag := "warn: " + scorecard.HistoryPath + ":1 [history-unreadable]\n" +
		"  cannot read " + scorecard.HistoryPath + ": open " + scorecard.HistoryPath + ": permission denied\n" +
		"  hint: the portal is built without a trend; fix the file's permissions or " +
		"delete it and let `landsraad score --history` write a fresh one\n"
	if !strings.Contains(errOut, wantDiag) {
		t.Errorf("stderr:\n%s\nmust contain:\n%s", errOut, wantDiag)
	}

	// Spec §12: the degraded state is visible in the ARTIFACT, not only a log.
	page := string(files["scorecard/index.html"])
	wantOnPage := "scorecard-history.csv is present but could not be read, so no trend is shown."
	if !strings.Contains(page, wantOnPage) {
		t.Errorf("the scorecard page does not say the history was unreadable:\n%s", page)
	}
	if strings.Contains(page, "No history yet") {
		t.Error("the page tells the reader to set up a CI job for a file that is already there")
	}
}

// A history file that is genuinely absent keeps the original advice: that
// reader really does need to set the CI job up.
func TestBuildStillSaysNoHistoryWhenThereIsNoFile(t *testing.T) {
	files, code, errOut := buildSiteMap(t, buildFS(), buildOpts())
	if code != exitOK {
		t.Fatalf("exit = %d:\n%s", code, errOut)
	}
	page := string(files["scorecard/index.html"])
	if !strings.Contains(page, "No history yet") {
		t.Errorf("an absent history file must still ask for the CI job:\n%s", page)
	}
	if strings.Contains(errOut, "history-unreadable") {
		t.Errorf("an absent file is not an error to report:\n%s", errOut)
	}
}

// The plan's Global Constraints: every diagnostic carries a file and a line
// and says what to do. build printed "%s: %s" — severity and message — and
// dropped the file, the line, the check name and the hint, which is most of
// what a reader needs and all of what Plan 3's diagnostics were written to
// carry.
func TestBuildPrintsWholeDiagnosticsNotJustTheirMessages(t *testing.T) {
	fsys := buildFS()
	fsys["services/ledger-api/service.yaml"] = &fstest.MapFile{Data: []byte(
		"apiVersion: landsraad/v1\nkind: Service\nmetadata:\n  name: ledger-api\n" +
			"  owner: team-ghost\n  tier: 1\n  lifecycle: production\nspec:\n" +
			"  path: services/ledger-api\n")}

	_, code, errOut := buildSiteMap(t, fsys, buildOpts())
	if code != exitValidation {
		t.Fatalf("exit = %d, want %d", code, exitValidation)
	}
	// The whole rendering, asserted exactly: the file, the line, the check
	// name and the hint were all thrown away by the old "%s: %s" line, and a
	// substring check for any one of them would pass against a version that
	// still dropped the rest.
	want := "error: services/ledger-api/service.yaml:4 [unknown-owner]\n" +
		"  owner \"team-ghost\" is not defined in teams.yaml\n" +
		"  hint: known teams: [team-payments]\n" +
		"refusing to build a portal from a catalog with errors; it would publish the broken state as if it were the truth\n"
	if errOut != want {
		t.Errorf("stderr =\n%s\nwant\n%s", errOut, want)
	}
}

// A documentation filename is USER DATA, and it becomes part of a page path:
// docsFor walks every *.md under spec.docs and emits entityDir + "docs/" +
// htmlSuffix(rel), where htmlSuffix is a bare suffix swap. So a file called
// "2024-06-01T09:00-incident.md" produces a site path containing a colon,
// which writeSite's path guard rejects — and rejecting it there aborts the
// whole build, after the output directory has already been half-updated, with
// a message telling the user to file a landsraad bug about their own filename.
//
// The build must survive it. The one page is dropped, by name, with a
// diagnostic that says what to rename.
func TestBuildSurvivesADocumentationFilenameThatCannotBecomeAPagePath(t *testing.T) {
	fsys := buildFS()
	fsys["services/ledger-api/service.yaml"] = &fstest.MapFile{Data: []byte(
		"apiVersion: landsraad/v1\nkind: Service\nmetadata:\n  name: ledger-api\n" +
			"  owner: team-payments\n  tier: 1\n  lifecycle: production\nspec:\n" +
			"  path: services/ledger-api\n  docs: services/ledger-api/docs\n")}
	fsys["services/ledger-api/docs/2024-06-01T09:00-incident.md"] = &fstest.MapFile{
		Data: []byte("# Incident\n\nWhat happened.\n")}
	fsys["services/ledger-api/docs/rollback.md"] = &fstest.MapFile{
		Data: []byte("# Rollback\n\nHow to roll back.\n")}

	files, code, errOut := buildSiteMap(t, fsys, buildOpts())
	if code != exitOK {
		t.Fatalf("a filename landsraad cannot publish must not fail the build, got exit %d:\n%s", code, errOut)
	}

	// The sibling document is unaffected: accumulate and skip, never stop.
	if _, ok := files["entity/service/ledger-api/docs/rollback.html"]; !ok {
		t.Errorf("the other documentation page must still be emitted; got %v", keysOf(files))
	}
	if _, ok := files["entity/service/ledger-api/index.html"]; !ok {
		t.Error("the entity page must still be emitted")
	}
	for p := range files {
		if strings.Contains(p, ":") || strings.Contains(p, `\`) {
			t.Errorf("a path writeSite would refuse reached the output: %q", p)
		}
	}

	wantDiag := "warn: services/ledger-api/docs/2024-06-01T09:00-incident.md:1 [docs-filename]\n" +
		"  cannot publish services/ledger-api/docs/2024-06-01T09:00-incident.md: " +
		"its name would make the page path \"entity/service/ledger-api/docs/2024-06-01T09:00-incident.html\", " +
		"which landsraad cannot write\n" +
		"  hint: rename the file without \":\" or \"\\\" — a documentation filename becomes part of its page's URL\n"
	if !strings.Contains(errOut, wantDiag) {
		t.Errorf("stderr:\n%s\nmust contain:\n%s", errOut, wantDiag)
	}

	// The user-visible half: writeSite is where the guard lives, so the whole
	// command has to survive, not just Build. This also pins that the guard
	// stays unreachable for user data — if a future change lets such a path out
	// of render again, this fails here rather than on somebody's machine.
	var files2 []emit.File
	for _, p := range keysOf(files) {
		files2 = append(files2, emit.File{Path: p, Data: files[p]})
	}
	if err := writeSite(t.TempDir(), files2, false, io.Discard); err != nil {
		t.Fatalf("writeSite must not abort the build over a documentation filename: %v", err)
	}
}

func keysOf(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestBuildIsPureAndWritesNothing(t *testing.T) {
	fsys := buildFS()
	before := len(fsys)
	buildSiteMap(t, fsys, buildOpts())
	if len(fsys) != before {
		t.Error("Build must not write into the filesystem it reads")
	}
}

// Spec §12: a fetch failure is a hard failure. A portal quietly missing
// three services is worse than no portal.
func TestBuildRefusesAFailedFetch(t *testing.T) {
	w := &workspace{
		sources:  catalog.Sources{"platform": goodFixtureFS(t)},
		patterns: map[string][]string{"platform": {"services/*"}},
		local:    "platform",
		failures: []repoFailure{{
			Name: "edge-gateway", Line: 4, Kind: "github",
			Err: &fetch.StatusError{Status: 404, Method: "GET", Endpoint: "/repos/org/edge-gateway", Body: "Not Found", RateRemaining: -1},
		}},
	}
	var errOut bytes.Buffer
	files, code := Build(goodFixtureFS(t), w, &errOut, BuildOptions{Now: testNow, Version: "test"})

	if code != exitUsage {
		t.Errorf("exit code = %d, want %d", code, exitUsage)
	}
	if files != nil {
		t.Error("Build produced files despite a failed fetch")
	}
	want := "error: repos.yaml:4: cannot read edge-gateway: not found. A private repository with no token " +
		"looks exactly like this; check the url and that LANDSRAAD_TOKEN_EDGE_GATEWAY or GITHUB_TOKEN is set\n"
	if got := errOut.String(); !strings.Contains(got, want) {
		t.Errorf("stderr =\n%s\nwant it to contain\n%s", got, want)
	}
	// The refusal trailer, exact and singular: one repository, "repository"
	// not "repositories".
	wantTrailer := "refusing to render a portal that is missing 1 repository; " +
		"pass --allow-partial to render one anyway, with a banner saying so\n"
	if got := errOut.String(); !strings.HasSuffix(got, wantTrailer) {
		t.Errorf("stderr =\n%s\nmust end with\n%s", got, wantTrailer)
	}
}

// --allow-partial downgrades it, and the banner names the repositories that
// actually failed -- which is the whole difference from the scaffold this
// replaces.
func TestBuildAllowPartialNamesTheFailures(t *testing.T) {
	w := &workspace{
		sources:  catalog.Sources{"platform": goodFixtureFS(t)},
		patterns: map[string][]string{"platform": {"services/*"}},
		local:    "platform",
		failures: []repoFailure{
			{Name: "edge-gateway", Line: 4, Err: errors.New("boom")},
			{Name: "billing", Line: 7, Err: errors.New("boom")},
		},
	}
	var errOut bytes.Buffer
	files, code := Build(goodFixtureFS(t), w, &errOut, BuildOptions{
		Now: testNow, Version: "test", AllowPartial: true,
	})
	if code != exitOK {
		t.Fatalf("exit code = %d, want %d; stderr:\n%s", code, exitOK, errOut.String())
	}
	want := "This portal is incomplete: billing and edge-gateway could not be read, " +
		"so their services are missing from this catalog."
	var found bool
	for _, f := range files {
		if strings.Contains(string(f.Data), want) {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("no generated page carries the banner %q", want)
	}
	// warn:, not error: -- and no refusal trailer, since --allow-partial
	// downgrades it. Exact and sorted by name, same as the errors above.
	wantWarnings := "warn: repos.yaml:7: cannot read billing: boom\n" +
		"warn: repos.yaml:4: cannot read edge-gateway: boom\n"
	if got := errOut.String(); !strings.Contains(got, wantWarnings) {
		t.Errorf("stderr =\n%s\nmust contain\n%s", got, wantWarnings)
	}
}

// errFetcher is a host that refuses to say when anything last changed.
//
// Only LastEdit is reachable: these tests build a workspace directly rather
// than through openRepos, so a call to Open, Expand or Fetch would mean the
// test is exercising something it did not mean to.
type errFetcher struct{ err error }

func (f errFetcher) Open(context.Context, []string) (*fetch.FS, error) {
	panic("errFetcher.Open: openRepos is not part of this test")
}
func (f errFetcher) Expand(context.Context, *fetch.FS, []string) error {
	panic("errFetcher.Expand: openRepos is not part of this test")
}
func (f errFetcher) Fetch(context.Context, *fetch.FS, []string) error {
	panic("errFetcher.Fetch: openRepos is not part of this test")
}
func (f errFetcher) LastEdit(context.Context, string) (time.Time, bool, error) {
	return time.Time{}, false, f.err
}

// fixedEditFetcher is a host with one answer for every path. Like
// errFetcher, only LastEdit is reachable.
type fixedEditFetcher struct {
	t     time.Time
	known bool
}

func (f fixedEditFetcher) Open(context.Context, []string) (*fetch.FS, error) {
	panic("fixedEditFetcher.Open: openRepos is not part of this test")
}
func (f fixedEditFetcher) Expand(context.Context, *fetch.FS, []string) error {
	panic("fixedEditFetcher.Expand: openRepos is not part of this test")
}
func (f fixedEditFetcher) Fetch(context.Context, *fetch.FS, []string) error {
	panic("fixedEditFetcher.Fetch: openRepos is not part of this test")
}
func (f fixedEditFetcher) LastEdit(context.Context, string) (time.Time, bool, error) {
	return f.t, f.known, nil
}

// multiLastEdit's routes other than a host error, which
// TestBuildReportsAHostThatCannotAnswerDocsFresh covers. None of these fail,
// so none may record a failure.
func TestMultiLastEditRoutesEachRepository(t *testing.T) {
	when := time.Date(2026, 8, 1, 9, 30, 0, 0, time.UTC)
	w := &workspace{
		local: "platform",
		fetchers: map[string]fetch.Fetcher{
			"edge-gateway": fixedEditFetcher{t: when, known: true},
			"billing":      fixedEditFetcher{known: false},
		},
		edits: newLastEditLog(),
	}
	lastEdit := multiLastEdit(context.Background(), t.TempDir(), w)

	if got, ok := lastEdit("edge-gateway", "docs"); !ok || !got.Equal(when) {
		t.Errorf("remote: LastEdit = %v, %v; want %v, true — the host's answer", got, ok, when)
	}
	if got, ok := lastEdit("billing", "docs"); ok {
		t.Errorf("remote with no history: LastEdit = %v, true; want false — unknown, not a date", got)
	}
	if got, ok := lastEdit("nobody", "docs"); ok {
		t.Errorf("repository with no fetcher: LastEdit = %v, true; want false", got)
	}
	if got := w.TakeLastEditFailures(); len(got) != 0 {
		t.Errorf("recorded %v, want no failures: nothing here failed", got)
	}
}

// remoteWithTwoDocumentedServices is a fetched repository holding two
// entities that both have documentation, so docs-fresh asks its host twice.
func remoteWithTwoDocumentedServices() fstest.MapFS {
	service := func(name string) []byte {
		return []byte("apiVersion: landsraad/v1\nkind: Service\nmetadata:\n  name: " + name +
			"\n  owner: team-payments\n  tier: 1\n  lifecycle: production\nspec:\n  path: " + name +
			"\n  docs: " + name + "/docs\n")
	}
	return fstest.MapFS{
		"edge/service.yaml":   {Data: service("edge")},
		"edge/docs/index.md":  {Data: []byte("# Edge\n\nHow the gateway works.\n")},
		"relay/service.yaml":  {Data: service("relay")},
		"relay/docs/index.md": {Data: []byte("# Relay\n\nHow the relay works.\n")},
	}
}

// A host that cannot answer docs-fresh must reach stderr AND the artifact.
//
// scorecard.LastEditFunc is (time.Time, bool) with no error channel, and
// multiLastEdit used to discard the error: an expired GITHUB_TOKEN, a spent
// rate limit or a host 500 during Score rendered as "docs-fresh:
// not-reported" for every entity in every remote repository, byte-identical
// to a host that genuinely has no answer, with build exiting 0 and the
// portal carrying no banner. That is the silent degradation
// reportFetchFailures exists to prevent for phases 1 and 2.
func TestBuildReportsAHostThatCannotAnswerDocsFresh(t *testing.T) {
	w := &workspace{
		sources: catalog.Sources{
			"platform":     goodFixtureFS(t),
			"edge-gateway": remoteWithTwoDocumentedServices(),
		},
		patterns: map[string][]string{"platform": {"services/*"}, "edge-gateway": {"*"}},
		local:    "platform",
		// Where each entry sits in repos.yaml: the warning points at the one
		// that named the repository whose host failed (ruling R38).
		lines: map[string]int{"platform": 2, "edge-gateway": 5},
		fetchers: map[string]fetch.Fetcher{
			"edge-gateway": errFetcher{err: errors.New("GET /repos/org/edge-gateway/commits: HTTP 401: Bad credentials")},
		},
		edits: newLastEditLog(),
	}

	var errOut bytes.Buffer
	files, code := Build(goodFixtureFS(t), w, &errOut, BuildOptions{
		Now: buildNow, Version: "test",
		LastEdit: multiLastEdit(context.Background(), t.TempDir(), w),
	})
	if code != exitOK {
		t.Fatalf("exit = %d, want %d; stderr:\n%s", code, exitOK, errOut.String())
	}

	wantDiag := "warn: repos.yaml:5 [docs-fresh-unavailable]\n" +
		"  cannot ask edge-gateway's host when its files last changed: " +
		"GET /repos/org/edge-gateway/commits: HTTP 401: Bad credentials\n" +
		"  hint: docs-fresh is reported as not-reported for every entity in this repository; " +
		"check that LANDSRAAD_TOKEN_EDGE_GATEWAY is current and that the host is reachable\n"
	if got := errOut.String(); !strings.Contains(got, wantDiag) {
		t.Errorf("stderr =\n%s\nmust contain\n%s", got, wantDiag)
	}
	// Once, not once per file. Both entities in this repository asked, and a
	// repository whose token died fails for every path in it.
	if n := strings.Count(errOut.String(), "[docs-fresh-unavailable]"); n != 1 {
		t.Errorf("the failure is reported %d times, want 1: two entities asked the same dead host", n)
	}

	wantBanner := "Documentation freshness is unknown for edge-gateway: its host did not answer, " +
		"so docs-fresh is not reported for its services."
	var found bool
	for _, f := range files {
		if strings.Contains(string(f.Data), wantBanner) {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("no generated page carries the banner %q", wantBanner)
	}
}

// --allow-partial with nothing left to be partial about must say so, and
// must not exit 2.
//
// assemble's "no service.yaml found in any configured repository" is gated on
// len(src) > 1, so with zero surviving sources it emitted nothing and
// returned nil, and Build took the cat == nil branch: two warn: lines, then
// "refusing to build a portal from a catalog with errors", then exit 2.
// Nobody's catalog had errors -- the network failed, and the user explicitly
// asked for partial. Exit 2 means "your YAML is wrong" everywhere else in
// this tool. The len(src) > 1 gate is deliberately untouched; it is what
// keeps a genuine single-repository run to exactly one rich error.
func TestBuildAllowPartialWithEveryRepositoryFailedExplainsItself(t *testing.T) {
	w := &workspace{
		sources:  catalog.Sources{},
		patterns: map[string][]string{},
		failures: []repoFailure{
			{Name: "edge-gateway", Err: errors.New("boom")},
			{Name: "platform", Err: errors.New("boom")},
		},
		edits: newLastEditLog(),
	}
	var errOut bytes.Buffer
	files, code := Build(goodFixtureFS(t), w, &errOut, BuildOptions{
		Now: buildNow, Version: "test", AllowPartial: true,
	})
	if code != exitUsage {
		t.Errorf("exit = %d, want %d: the network failed, not the catalog", code, exitUsage)
	}
	if files != nil {
		t.Error("Build produced files with no repository to build from")
	}
	want := "warn: cannot read edge-gateway: boom\n" +
		"warn: cannot read platform: boom\n" +
		"every repository failed, so there is nothing to build; " +
		"--allow-partial renders the repositories that could be read, and none could\n"
	if got := errOut.String(); got != want {
		t.Errorf("stderr =\n%s\nwant\n%s", got, want)
	}
}

// The refusal trailer goes through plural: TestBuildRefusesAFailedFetch
// pins the singular ("1 repository"); this pins the plural two failures
// produce ("2 repositories"). Exercised directly against
// reportFetchFailures, whose whole output is deterministic, rather than
// through Build, so the assertion can be the entire buffer rather than a
// substring.
func TestReportFetchFailuresRefusalTrailerIsPlural(t *testing.T) {
	fails := []repoFailure{
		{Name: "edge-gateway", Err: errors.New("boom")},
		{Name: "billing", Err: errors.New("boom")},
	}
	var errOut bytes.Buffer
	code := reportFetchFailures(fails, false, &errOut)
	if code != exitUsage {
		t.Errorf("code = %d, want %d", code, exitUsage)
	}
	want := "error: cannot read billing: boom\n" +
		"error: cannot read edge-gateway: boom\n" +
		"refusing to render a portal that is missing 2 repositories; " +
		"pass --allow-partial to render one anyway, with a banner saying so\n"
	if got := errOut.String(); got != want {
		t.Errorf("errOut = %q, want %q", got, want)
	}
}

// The whole line a user reads for a failed blob, with R38's repos.yaml line
// in front of it: the repository named once.
func TestReportFetchFailuresNamesAFailedBlobsRepositoryOnce(t *testing.T) {
	fails := []repoFailure{{
		Name: "edge-gateway", Line: 4, Kind: "github",
		Err: &fetch.FetchError{Paths: []string{"docs/index.md"}, Err: errors.New("boom")},
	}}
	var errOut bytes.Buffer
	if code := reportFetchFailures(fails, false, &errOut); code != exitUsage {
		t.Errorf("code = %d, want %d", code, exitUsage)
	}
	want := "error: repos.yaml:4: cannot read edge-gateway: cannot fetch docs/index.md: boom\n" +
		"refusing to render a portal that is missing 1 repository; " +
		"pass --allow-partial to render one anyway, with a banner saying so\n"
	if got := errOut.String(); got != want {
		t.Errorf("errOut = %q, want %q", got, want)
	}
}

func TestPartialBanner(t *testing.T) {
	for _, tt := range []struct {
		name  string
		fails []repoFailure
		edits []repoEditFailure
		want  string
	}{
		{"none", nil, nil, ""},
		{
			"one",
			[]repoFailure{{Name: "billing"}}, nil,
			"This portal is incomplete: billing could not be read, so its services are missing from this catalog.",
		},
		{
			"two, named in sorted order",
			[]repoFailure{{Name: "edge-gateway"}, {Name: "billing"}}, nil,
			"This portal is incomplete: billing and edge-gateway could not be read, so their services are missing from this catalog.",
		},
		{
			"three",
			[]repoFailure{{Name: "c"}, {Name: "a"}, {Name: "b"}}, nil,
			"This portal is incomplete: a, b and c could not be read, so their services are missing from this catalog.",
		},
		// Fix round 2: a host that answered the tree listing and then refused
		// the commits endpoint is a second degraded mode. The repository IS in
		// the catalog; what is missing is every docs-fresh result in it.
		{
			"one repository's docs-fresh went unanswered",
			nil, []repoEditFailure{{Repo: "edge-gateway", Err: errors.New("boom")}},
			"Documentation freshness is unknown for edge-gateway: its host did not answer, " +
				"so docs-fresh is not reported for its services.",
		},
		{
			"two repositories' docs-fresh went unanswered, named in sorted order",
			nil, []repoEditFailure{{Repo: "edge-gateway"}, {Repo: "billing"}},
			"Documentation freshness is unknown for billing and edge-gateway: their hosts did not answer, " +
				"so docs-fresh is not reported for their services.",
		},
		{
			"both degraded modes at once",
			[]repoFailure{{Name: "billing"}}, []repoEditFailure{{Repo: "edge-gateway"}},
			"This portal is incomplete: billing could not be read, so its services are missing from this catalog. " +
				"Documentation freshness is unknown for edge-gateway: its host did not answer, " +
				"so docs-fresh is not reported for its services.",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := partialBanner(tt.fails, tt.edits); got != tt.want {
				t.Errorf("partialBanner = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFailureMessage(t *testing.T) {
	for _, tt := range []struct {
		name string
		f    repoFailure
		want string
	}{
		{
			"not found says why it might not be",
			repoFailure{Name: "edge", Kind: "github", Err: &fetch.StatusError{Status: 404, RateRemaining: -1}},
			"cannot read edge: not found. A private repository with no token looks exactly like this; " +
				"check the url and that LANDSRAAD_TOKEN_EDGE or GITHUB_TOKEN is set",
		},
		{
			"rejected token",
			repoFailure{Name: "edge", Kind: "github", Err: &fetch.StatusError{Status: 401, RateRemaining: -1}},
			"cannot read edge: the host rejected the token; check that LANDSRAAD_TOKEN_EDGE or GITHUB_TOKEN is current and has read access",
		},
		{
			"rate limited names the reset",
			repoFailure{Name: "edge", Kind: "github", Err: &fetch.StatusError{
				Status: 403, RateRemaining: 0,
				RateReset: time.Date(2026, 9, 10, 15, 4, 5, 0, time.UTC),
			}},
			"cannot read edge: the host's rate limit is spent until 2026-09-10T15:04:05Z; " +
				"an unauthenticated build gets 60 requests an hour, an authenticated one 5000",
		},
		// A self-hosted GitLab's URL need not contain "gitlab" anywhere --
		// e.g. https://git.example.com/org/repo with host: gitlab in
		// repos.yaml. Kind comes from config.Repo.HostKind, which honours
		// that host: key; a substring match on the URL would miss it and
		// send the reader to set GITHUB_TOKEN for a GitLab failure.
		{
			"self-hosted gitlab names GITLAB_TOKEN even though the url doesn't say gitlab",
			repoFailure{Name: "edge", Kind: "gitlab",
				Err: &fetch.StatusError{Status: 404, RateRemaining: -1}},
			"cannot read edge: not found. A private repository with no token looks exactly like this; " +
				"check the url and that LANDSRAAD_TOKEN_EDGE or GITLAB_TOKEN is set",
		},
		// HostKind could not tell (no host: key, and the hostname is
		// neither github.com nor gitlab.com). Naming a host-wide variable
		// here would be a guess with the same failure mode this exists to
		// avoid, so the hint names only the per-repository variable.
		{
			"unknown kind names only the per-repository variable",
			repoFailure{Name: "edge", Kind: "",
				Err: &fetch.StatusError{Status: 404, RateRemaining: -1}},
			"cannot read edge: not found. A private repository with no token looks exactly like this; " +
				"check the url and that LANDSRAAD_TOKEN_EDGE is set",
		},
		// A FetchError used to name its repository too, so this line said
		// it twice: "cannot read edge: edge: cannot fetch docs/index.md: boom".
		{
			"a failed blob names the repository once",
			repoFailure{Name: "edge", Kind: "github", Err: &fetch.FetchError{
				Paths: []string{"docs/index.md"}, Err: errors.New("boom"),
			}},
			"cannot read edge: cannot fetch docs/index.md: boom",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := failureMessage(tt.f); got != tt.want {
				t.Errorf("failureMessage = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestBuildExitsWhenReposYAMLIsMalformed pins newBuildCmd's own openRepos
// gate, which had no subprocess test of its own even though serve's
// identical gate (TestServeWithoutWatchExitsWhenReposYAMLIsMalformed) does.
//
// build used to exit 1 (exitUsage) here while validate and serve exited 2
// for the same repos.yaml. Ruling R36 settled it: a mistake in a file the
// user wrote exits 2 in every command, and 1 is kept for landsraad being
// unable to run.
func TestBuildExitsWhenReposYAMLIsMalformed(t *testing.T) {
	dir := materialize(t, malformedReposFixture())
	r := run(t, dir, "build")
	if r.exitCode != exitValidation {
		t.Fatalf("exit = %d, want %d; stderr:\n%s", r.exitCode, exitValidation, r.stderr)
	}
	if r.stderr != malformedReposStderr {
		t.Errorf("stderr = %q, want %q", r.stderr, malformedReposStderr)
	}
}

// The portal shows the scorecard, so build refuses an invalid standards.yaml
// for the same reason score does: exit 2 rather than publishing a score
// against the published defaults as if it were the team's standard.
func TestBuildRefusesAStandardsFileWithErrors(t *testing.T) {
	fsys := buildFS()
	fsys["standards.yaml"] = &fstest.MapFile{Data: []byte("checks: [not, a, map]\n")}
	var errOut bytes.Buffer

	files, code := Build(fsys, buildWorkspace(t, fsys), &errOut, buildOpts())

	if code != exitValidation {
		t.Fatalf("exit = %d, want %d; stderr:\n%s", code, exitValidation, errOut.String())
	}
	if files != nil {
		t.Errorf("files = %d, want none: nothing is rendered", len(files))
	}
	const refusal = "refusing to build a portal scored against a standards.yaml with errors; fix it, or delete it to use the published defaults\n"
	if !strings.HasSuffix(errOut.String(), refusal) {
		t.Errorf("stderr must end with the refusal\n got: %q\nwant suffix: %q", errOut.String(), refusal)
	}
	// The reason precedes the refusal: Build reports the shared collector,
	// which standardsFor now fills instead of printing on its own.
	const reason = "error: standards.yaml:1 [standards-schema]\n  at '/checks': unknown field 'checks'\n"
	if !strings.Contains(errOut.String(), reason) {
		t.Errorf("stderr must name what is wrong with standards.yaml\n got: %q\nwant: %q", errOut.String(), reason)
	}
}
