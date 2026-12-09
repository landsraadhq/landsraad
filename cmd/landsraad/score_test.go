package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/landsraadhq/landsraad/internal/config"
	"github.com/landsraadhq/landsraad/internal/diag"
	"github.com/landsraadhq/landsraad/internal/scorecard"
)

var testNow = time.Date(2026, 9, 9, 12, 0, 0, 0, time.UTC)

func scoreFS() fstest.MapFS {
	return fstest.MapFS{
		"teams.yaml": {Data: []byte("teams:\n  - name: team-payments\n    members: [alice]\n    slack: \"#pay\"\n    pagerduty: PAY\n")},
		"repos.yaml": {Data: []byte("repos:\n  - url: https://github.com/org/monorepo\n    paths: [services/*]\n")},
		"services/api/service.yaml": {Data: []byte(`apiVersion: landsraad/v1
kind: Service
metadata:
  name: api
  description: The API.
  owner: team-payments
  tier: 1
  lifecycle: production
spec:
  path: services/api
`)},
	}
}

func scoreOpts() ScoreOptions {
	return ScoreOptions{
		Format:   diagText(),
		FailOn:   config.SevRequired,
		Now:      testNow,
		LastEdit: func(string, string) (time.Time, bool) { return time.Time{}, false },
	}
}

// A tier-1 service with no runbook, no SLO and no alerts fails required
// checks, so the gate trips with exit 3 — not 2, which means broken metadata.
func TestScoreExitsThreeWhenARequiredCheckFails(t *testing.T) {
	var out, errOut bytes.Buffer

	_, code := Score(scoreFS(), &out, &errOut, scoreOpts())

	if code != exitScorecard {
		t.Fatalf("exit = %d, want %d; stderr:\n%s", code, exitScorecard, errOut.String())
	}
	if code == exitValidation {
		t.Error("a failing check is not a validation error; those are different problems for different people")
	}
}

// The metadata is fine, so validation must not be what fails.
func TestScoreDoesNotReportValidationErrorsForACleanCatalog(t *testing.T) {
	var out, errOut bytes.Buffer
	Score(scoreFS(), &out, &errOut, scoreOpts())
	if strings.Contains(errOut.String(), "refusing") {
		t.Errorf("the catalog is valid; stderr should not refuse:\n%s", errOut.String())
	}
}

// Stream contract (spec §12): --format json puts only JSON on stdout. Plan 1
// established this because a JSON array followed by "ok: ..." parses nowhere.
func TestScoreJSONOutputIsParseable(t *testing.T) {
	var out, errOut bytes.Buffer
	opts := scoreOpts()
	opts.JSON = true

	Score(scoreFS(), &out, &errOut, opts)

	var payload struct {
		Entities []struct {
			Ref        string  `json:"ref"`
			Tier       int     `json:"tier"`
			Owner      string  `json:"owner"`
			Score      float64 `json:"score"`
			Passed     int     `json:"passed"`
			Applicable int     `json:"applicable"`
			Results    []struct {
				Check  string `json:"check"`
				Status string `json:"status"`
				Detail string `json:"detail"`
			} `json:"results"`
		} `json:"entities"`
		Teams []struct {
			Team  string  `json:"team"`
			Score float64 `json:"score"`
		} `json:"teams"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("stdout must be parseable JSON: %v\n%s", err, out.String())
	}
	if len(payload.Entities) != 1 {
		t.Fatalf("got %d entities, want 1", len(payload.Entities))
	}
	if payload.Entities[0].Ref != "service:api" {
		t.Errorf("ref = %q, want service:api", payload.Entities[0].Ref)
	}
}

// --fail-on warn is the ratchet: a team that has cleared the required checks
// opts into gating on warn too.
func TestScoreFailOnWarnGatesMore(t *testing.T) {
	fsys := scoreFS()
	// A tier-3 service: runbook-present is warn, not required.
	fsys["services/api/service.yaml"] = &fstest.MapFile{Data: []byte(`apiVersion: landsraad/v1
kind: Service
metadata:
  name: api
  description: The API.
  owner: team-payments
  tier: 3
  lifecycle: production
spec:
  path: services/api
  slo:
    - { name: availability, target: "99.9%", window: 30d }
  alerts: services/api/alerts.yaml
  docs: services/api/docs
`)}
	fsys["services/api/alerts.yaml"] = &fstest.MapFile{Data: []byte(
		"groups:\n  - name: api\n    rules:\n      - alert: Down\n        expr: up == 0\n")}
	fsys["services/api/docs/index.md"] = &fstest.MapFile{Data: []byte("# Docs\n\ncontent\n")}

	var out, errOut bytes.Buffer
	if _, code := Score(fsys, &out, &errOut, scoreOpts()); code != exitOK {
		t.Fatalf("at tier 3 with --fail-on required, exit = %d, want %d; stderr:\n%s", code, exitOK, errOut.String())
	}

	opts := scoreOpts()
	opts.FailOn = config.SevWarn
	out.Reset()
	errOut.Reset()
	if _, code := Score(fsys, &out, &errOut, opts); code != exitScorecard {
		t.Fatalf("--fail-on warn must gate on runbook-present, exit = %d, want %d", code, exitScorecard)
	}
}

// A repository with no standards.yaml is scored against spec §6's defaults,
// and told so. Scoring against nothing would report a perfect score having
// checked nothing.
func TestScoreAnnouncesTheDefaultStandards(t *testing.T) {
	var out, errOut bytes.Buffer
	Score(scoreFS(), &out, &errOut, scoreOpts())
	if !strings.Contains(errOut.String(), "no standards.yaml found") {
		t.Errorf("the default matrix must be announced, got:\n%s", errOut.String())
	}
}

// Broken metadata is exit 2, and scoring does not happen: a score computed
// from a catalog with a dangling ref is a number nobody should act on.
func TestScoreExitsTwoOnABrokenCatalog(t *testing.T) {
	fsys := scoreFS()
	fsys["services/api/service.yaml"] = &fstest.MapFile{Data: []byte(`apiVersion: landsraad/v1
kind: Service
metadata:
  name: api
  description: The API.
  owner: team-nope
  tier: 1
  lifecycle: production
spec:
  path: services/api
`)}

	var out, errOut bytes.Buffer
	if _, code := Score(fsys, &out, &errOut, scoreOpts()); code != exitValidation {
		t.Fatalf("exit = %d, want %d", code, exitValidation)
	}
}

// Fix round 2 (coordinator review): score shares the same regression gen
// had — a single-repository, zero-match run used to produce two "no
// entities" diagnostics instead of main's one, with the gating error
// losing the list of searched paths. Pinned here the same way as
// TestGenOnZeroMatchRepositoryEmitsExactlyOneDiagnostic in gen_test.go, so
// both consumers of the parseRepo/assemble split are covered.
func TestScoreOnZeroMatchRepositoryEmitsExactlyOneDiagnostic(t *testing.T) {
	fsys := scoreFS()
	fsys["repos.yaml"] = &fstest.MapFile{Data: []byte("repos:\n  - url: https://github.com/org/monorepo\n    paths: [nope/*]\n")}

	var out, errOut bytes.Buffer
	_, code := Score(fsys, &out, &errOut, scoreOpts())

	if code != exitValidation {
		t.Fatalf("exit = %d, want %d", code, exitValidation)
	}
	want := "error: repos.yaml:1 [no-entities]\n" +
		"  no service.yaml found under any configured path (nope/*)\n" +
		"  hint: add a repos.yaml listing the paths your services live under\n"
	if out.String() != want {
		t.Errorf("stdout\n got:\n%s\nwant:\n%s", out.String(), want)
	}
}

// Ruling R46 for score, which reaches the same loadCatalog as gen. Score
// writes diagnostics to stdout on the error path (opts.Format.Write(out, ...)
// in Score, same as Gen's f.Write(out, ...)) and reserves stderr for the
// "refusing to score..." summary, the same split
// TestScoreOnZeroMatchRepositoryEmitsExactlyOneDiagnostic pins above.
func TestScoreReportsTeamsProblemsWhenReposYAMLFailedToParse(t *testing.T) {
	fsys := fstest.MapFS{
		"repos.yaml":                {Data: []byte("kind: Service\n  bad: indent\n")},
		"services/api/service.yaml": genFS()["services/api/service.yaml"],
	}
	var out, errOut bytes.Buffer

	_, code := Score(fsys, &out, &errOut, scoreOpts())

	if code != exitValidation {
		t.Fatalf("exit = %d, want %d", code, exitValidation)
	}
	if want := "teams.yaml not found at the repository root, so no owner can be resolved"; !strings.Contains(out.String(), want) {
		t.Errorf("score must report teams.yaml problems alongside repos-parse (R46); missing %q:\n%s", want, out.String())
	}
}

// Ruling R49 for score, the sibling of
// TestGenReportsOwnersSkippedWhenTheDefaultPatternsMatchNothing: score reaches
// the same assemble, whose empty-catalog branch returned above
// teams.ValidateOwners. Both commands are pinned because R43 is a claim about
// validate, gen and score agreeing on one directory, and a fix to the shared
// seam is not the same as evidence that both callers now agree.
func TestScoreReportsOwnersSkippedWhenTheDefaultPatternsMatchNothing(t *testing.T) {
	fsys := fstest.MapFS{
		"repos.yaml": {Data: []byte("kind: Service\n  bad: indent\n")},
		"teams.yaml": {Data: []byte("teams:\n  - name: platform\n   slack: \"#x\"\n")},
		// ApiServer/, not services/*: outside every config.DefaultPatterns()
		// glob, so the fallback finds nothing and the catalog is empty.
		"ApiServer/service.yaml": {Data: []byte("apiVersion: landsraad/v1\nkind: Service\nmetadata:\n" +
			"  name: api\n  owner: platform\n  tier: 1\n  lifecycle: production\nspec:\n  path: ApiServer\n")},
	}
	var out, errOut bytes.Buffer

	_, code := Score(fsys, &out, &errOut, scoreOpts())

	if code != exitValidation {
		t.Fatalf("exit = %d, want %d; stderr:\n%s", code, exitValidation, errOut.String())
	}
	want := "error: repos.yaml:2 [repos-parse]\n" +
		"  cannot parse repos file: yaml: line 2: mapping values are not allowed in this context\n" +
		"  hint: repos.yaml is a list under `repos:`, each entry with url and paths\n" +
		"info: teams.yaml:1 [owners-skipped]\n" +
		"  owner validation skipped: teams.yaml did not parse\n" +
		"  hint: no owner in this repository has been checked; fix the parse error in teams.yaml and rerun\n" +
		"error: teams.yaml:1 [teams-parse]\n" +
		"  cannot parse teams file: yaml: line 1: did not find expected '-' indicator\n" +
		"  hint: teams.yaml is a list under `teams:` with name, members, slack and pagerduty\n"
	if out.String() != want {
		t.Errorf("stdout\n got:\n%s\nwant:\n%s", out.String(), want)
	}
}

// An error raised during scoring — not only during loadCatalog — must also
// gate the exit code. Two producers reporting the same (entity, check) at the
// same instant is scorecard.Ingest's checks-tie error (spec §6: "a tie is an
// error rather than a coin flip"); it used to be printed to stderr but leave
// Score() reporting exitOK, because computeScore only checked HasErrors()
// once, before Ingest ran.
func TestScoreExitsTwoWhenIngestReportsATie(t *testing.T) {
	fsys := scoreFS()
	fsys[".landsraad/checks/a.yaml"] = &fstest.MapFile{Data: []byte(
		"apiVersion: landsraad/v1\nkind: CheckResults\nproducer: ci/a\ngeneratedAt: 2026-09-08T00:00:00Z\nresults:\n  - { entity: service:api, check: image-scanned, status: pass }\n")}
	fsys[".landsraad/checks/b.yaml"] = &fstest.MapFile{Data: []byte(
		"apiVersion: landsraad/v1\nkind: CheckResults\nproducer: ci/b\ngeneratedAt: 2026-09-08T00:00:00Z\nresults:\n  - { entity: service:api, check: image-scanned, status: fail }\n")}

	var out, errOut bytes.Buffer
	if _, code := Score(fsys, &out, &errOut, scoreOpts()); code != exitValidation {
		t.Fatalf("exit = %d, want %d (a checks-tie error must gate the exit code); stderr:\n%s", code, exitValidation, errOut.String())
	}
}

// opts.Format must hold on the broken-catalog error path too, not only on
// the success path (which opts.JSON controls). Score() writes diagnostics
// through opts.Format.Write when the catalog has errors; if that were
// hardcoded to the text formatter, `score --format json` would emit plain
// text on stdout for a broken catalog, breaking every consumer expecting
// only JSON there.
func TestScoreErrorPathHonoursTheJSONFormatter(t *testing.T) {
	fsys := scoreFS()
	fsys["services/api/service.yaml"] = &fstest.MapFile{Data: []byte(`apiVersion: landsraad/v1
kind: Service
metadata:
  name: api
  description: The API.
  owner: team-nope
  tier: 1
  lifecycle: production
spec:
  path: services/api
`)}

	var out, errOut bytes.Buffer
	opts := scoreOpts()
	opts.Format = diag.JSON{}

	if _, code := Score(fsys, &out, &errOut, opts); code != exitValidation {
		t.Fatalf("exit = %d, want %d", code, exitValidation)
	}
	var ds []diag.Diagnostic
	if err := json.Unmarshal(out.Bytes(), &ds); err != nil {
		t.Fatalf("stdout must be valid JSON diagnostics on the error path: %v\n%s", err, out.String())
	}
	if len(ds) == 0 {
		t.Fatal("expected at least one diagnostic for the unknown owner")
	}
}

// --history writes the trend row. Without it, score is read-only — and this
// test asserts BOTH halves: the previous version set History=true and checked
// only that a file came back, so it would have passed just as happily against
// a Score that appended to the history on every run whether or not it was
// asked to.
func TestScoreWritesHistoryOnlyWhenAsked(t *testing.T) {
	var out, errOut bytes.Buffer
	opts := scoreOpts()
	opts.History = true

	files, _ := Score(scoreFS(), &out, &errOut, opts)

	if len(files) != 1 || files[0].Path != scorecard.HistoryPath {
		t.Fatalf("want exactly one history file, got %+v", files)
	}
	if !strings.Contains(string(files[0].Data), "2026-09-09,service:api,1,team-payments,") {
		t.Errorf("history row missing:\n%s", files[0].Data)
	}

	out.Reset()
	errOut.Reset()
	if files, _ := Score(scoreFS(), &out, &errOut, scoreOpts()); len(files) != 0 {
		t.Errorf("score without --history must write nothing, got %+v", files)
	}
}

// Scoring must happen exactly once per run. --history used to run the whole
// pipeline a second time beside Score, which printed every line standardsFor
// writes directly to stderr twice — the fixture has no standards.yaml, so a
// real `score --history` announced the default matrix two times.
func TestScoreWithHistoryScoresOnlyOnce(t *testing.T) {
	var out, errOut bytes.Buffer
	opts := scoreOpts()
	opts.History = true

	Score(scoreFS(), &out, &errOut, opts)

	const announcement = "no standards.yaml found; scoring against the published defaults\n"
	if n := strings.Count(errOut.String(), announcement); n != 1 {
		t.Errorf("the default matrix was announced %d times, want 1; stderr:\n%s", n, errOut.String())
	}
}

// The same discarded-error shape as build's history read, one command over,
// and destructive rather than merely misleading: AppendHistory given no
// existing bytes produces a fresh file with one row, and newScoreCmd writes it
// straight over the real one. A history file that is present and unreadable
// was therefore the case in which every run ever recorded was silently
// replaced by today's.
func TestScoreRefusesToReplaceAHistoryFileItCannotRead(t *testing.T) {
	base := scoreFS()
	base[scorecard.HistoryPath] = &fstest.MapFile{Data: []byte(
		"date,ref,tier,owner,passed,applicable,score\n2026-01-01,service:api,1,team-payments,5,7,0.71\n")}
	fsys := unreadableFS{MapFS: base, path: scorecard.HistoryPath}

	var out, errOut bytes.Buffer
	opts := scoreOpts()
	opts.History = true

	files, code := Score(fsys, &out, &errOut, opts)

	if len(files) != 0 {
		t.Fatalf("nothing may be written over a history file that could not be read, got %+v", files)
	}
	want := "error: cannot read " + scorecard.HistoryPath + ": open " + scorecard.HistoryPath + ": permission denied\n" +
		"  not appending this run: writing a fresh file would replace the history already recorded there\n"
	if !strings.Contains(errOut.String(), want) {
		t.Errorf("stderr:\n%s\nmust contain:\n%s", errOut.String(), want)
	}
	// Refusing and then reporting success is the shape of the bug this
	// guard was added to prevent, one level up: a CI job running
	// `landsraad score --history` to record the trend went green forever
	// while recording nothing, because the run printed "error:" and exited
	// 0. Spec §12 reserves 0 for "clean", and 1 for a config error whoever
	// ran it must fix — which is exactly a file this process cannot read.
	if code != exitUsage {
		t.Errorf("exit = %d, want %d; a run that printed \"error:\" must not also report itself clean", code, exitUsage)
	}
	// And it preempts the gate rather than being masked by it: this fixture
	// is a tier-1 service failing required checks, so exit 3 is what a
	// history-blind Score would have returned here.
	if code == exitScorecard {
		t.Errorf("the gate must not mask a --history that did nothing")
	}
}

// A standards.yaml that exists but does not load is a file the user wrote
// with a problem in it: exit 2, and no score. It used to be announced and
// then replaced by the published defaults, which scored the catalog against
// a standard nobody wrote while the exit code reported success.
func TestScoreRefusesAStandardsFileWithErrors(t *testing.T) {
	fsys := scoreFS()
	fsys["standards.yaml"] = &fstest.MapFile{Data: []byte("checks: [not, a, map]\n")}
	var out, errOut bytes.Buffer

	files, code := Score(fsys, &out, &errOut, scoreOpts())

	if code != exitValidation {
		t.Fatalf("exit = %d, want %d; stderr:\n%s", code, exitValidation, errOut.String())
	}
	if files != nil {
		t.Errorf("files = %v, want none: nothing is scored", files)
	}
	const refusal = "refusing to score against a standards.yaml with errors; fix it, or delete it to score against the published defaults\n"
	if !strings.HasSuffix(errOut.String(), refusal) {
		t.Errorf("stderr must end with the refusal\n got: %q\nwant suffix: %q", errOut.String(), refusal)
	}
	if strings.Contains(errOut.String(), "scoring against the published defaults\n") {
		t.Errorf("an invalid standards.yaml must not fall back to the defaults, got:\n%s", errOut.String())
	}
}

// The refusal's reasons travel in the format the caller chose. standardsFor
// used to print them as text on stderr through a collector of its own, so
// `score --format json` exited 2 with a JSON payload holding no error at all.
func TestScoreRefusalCarriesStandardsErrorsInTheChosenFormat(t *testing.T) {
	fsys := scoreFS()
	fsys["standards.yaml"] = &fstest.MapFile{Data: []byte("checks: [not, a, map]\n")}
	opts := scoreOpts()
	opts.Format = diag.JSON{}
	var out, errOut bytes.Buffer

	if _, code := Score(fsys, &out, &errOut, opts); code != exitValidation {
		t.Fatalf("exit = %d, want %d; stderr:\n%s", code, exitValidation, errOut.String())
	}
	var got []diag.Diagnostic
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("stdout is not a JSON diagnostic list: %v\n%s", err, out.String())
	}
	var msgs []string
	for _, d := range got {
		if d.Check == "standards-schema" {
			msgs = append(msgs, d.Message)
		}
	}
	want := []string{
		"at '': missing properties 'apiVersion', 'kind', 'spec'",
		"at '/checks': unknown field 'checks'",
	}
	if strings.Join(msgs, "\n") != strings.Join(want, "\n") {
		t.Errorf("standards-schema messages on stdout\n got: %q\nwant: %q", msgs, want)
	}
}
