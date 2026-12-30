# Tasks

## 1. Config: label → pipeline mapping

- [x] 1.1 Add `EpicsConfig.Labels map[string]string` (`toml:"labels"`) for `[epics.labels]` label→pipeline, add `checkEpicLabels` that warns for each entry whose pipeline name has no `[pipelines.<name>]` (same wording as `checkEpicPipelines`) and for duplicate keys ignoring case, and wire it into `checkPipelines` — verify `go test ./internal/config -run TestPipeline` still passes and new `TestEpicLabels_WarnsMissingPipeline` passes
- [x] 1.2 Document `[epics.labels]` in `README.md` config reference with example and precedence note, and add an entry under `[Unreleased]` in `CHANGELOG.md` — verify `grep -q "epics.labels" README.md` and `grep -q "Let an epic choose its pipeline" CHANGELOG.md`

## 2. Epic labels storage

- [x] 2.1 Add `Labels []string` and `LabelsKnown bool` to `epic.Epic`, populate them in the epic issue fetch/refresh that already sets `Held`, and persist them in the snapshot — verify `go test ./internal/epic -run TestRefresh` (or `TestEpic`) shows `LabelsKnown` true and `Labels` contains the epic's GitHub labels, and a missing-fetch case leaves `LabelsKnown` false
- [x] 2.2 Add proto/state mapping for the new epic labels in `internal/api/convert.go` (and `proto/ghhud/v1/hub.proto` if surfaced there), with a round-trip test carrying a non-zero `Labels` value, and run `make proto` — verify `make proto-breaking` reports no breaking change

## 3. Pipeline resolution by epic label

- [x] 3.1 Change `EpicsConfig.PipelineFor` to `PipelineFor(epicLabels []string, repo string) (name string, p Pipeline, reason string, ok bool)` returning label match with reason `label:<label> → <pipeline>`, then org match with `org:<org> → <pipeline>`, then `default` — verify `go test ./internal/config -run TestPipelineFor_LabelPrecedence` covers: label picks over org, label with same pipeline deduped, no label falls to org, no label/org falls to default, and undefined pipeline returns `ok=false`
- [x] 3.2 Update `Dispatcher.pipelineFor(epicRef string, it model.Item)` to load the epic by `epicRef`, intersect its `Labels` with `EpicsConfig.Labels`, dedup pipeline names, return single match or `ok=false` for conflict / undefined / unconfirmed labels (`LabelsKnown==false`, `Why` = `epic labels not confirmed`) or missing epic (`Why` = `epic not found`), otherwise delegate to org/default — verify `go test ./internal/dispatch -run TestPipelineFor` covers: label only, org only, neither (default), both together (label wins), same pipeline via two labels, conflict (two labels → different pipelines), undefined name, and unconfirmed labels or missing epic blocking the start, each asserting `runner-unavailable` alert text
- [x] 3.3 Keep `review` on `agent` for label-chosen pipelines and confirm existing `stepWarning`/`stepTask` `review always runs on agent` path still fires — verify `go test ./internal/config -run TestPipelineWarnings` and `go test ./internal/dispatch -run TestStepTask_Review` pass

## 4. Runner-unavailable alert for label failures

- [x] 4.1 Thread the `runnerUnavailableError.Why` from 3.2 through `noteRunner`/`RunnersDown` so an undefined pipeline (`label "x" maps to "nope", which no [pipelines.nope] defines`), conflicting labels (`labels "a"→"p1" and "b"→"p2" conflict`), and unconfirmed labels or a missing epic (`epic labels not confirmed`, `epic not found`) raise `ALERT_TYPE_RUNNER_UNAVAILABLE` with that `Why` and leave the plan row in `NeedsYou` — verify `go test ./internal/dispatch -run TestRunnerUnavailable_Label` asserts the alert ref `owner/repo#N` and `Why` text, and that no fallback pipeline was tried
- [x] 4.2 Ensure a piece's own labels never affect routing and the supervisor never picks a pipeline — verify `go test ./internal/dispatch -run TestPipelineFor_PieceLabelsIgnored` (piece has label `lean` but its epic has none → org/default wins)

## 5. Visibility: Plan tab, epic list, run record

- [x] 5.1 Add `Pipeline` and `PipelineReason` to `PlanRow`, fill them in `Dispatcher.Plan`/`epicRows` from `pipelineFor`, and render as `pipeline (reason)` in the plan-tab snapshot — verify `go test ./internal/dispatch -run TestPlan_PipelineReason` asserts plan rows carry `label:…`, `org:…`, or `default` reasons
- [x] 5.2 Add `PipelineReason string` to `Record` alongside `Pipeline`, set it in `tagRun`/`startEpicPiece`/`startPieceStep`, persist it, and add additive proto field `pipeline_reason` with `internal/api/convert.go` line and non-zero round-trip test — verify `go test ./internal/api -run TestConvert_Run` and `make proto` / `make proto-breaking`
- [x] 5.3 Show `pipeline (reason)` in `gh-hud epic list` (`cmd/gh-hud/epic.go`) and in `hub.Backend`/`hub/hubtest.Fake` snapshot handling, with TUI test `TestUIStaysAClient` passing — verify `go test ./cmd/gh-hud -run TestEpicList` and `go test ./internal/ui -run TestUI` include the pipeline reason

## 6. Integration and gates

- [ ] 6.1 Run the full gate suite `make ci` (tidy, proto-check, lint, test with race/shuffle, vuln) and `make mac-check` / `make proto-breaking` / `make android` if proto changed — verify all checks pass and no CRAP/gaze ceiling regression in changed functions
