package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/gitops"
	"bitrail/internal/preflight"
)

// Round 1 discovery archive filenames when a 2nd round executes (M25).
const (
	questionsRound1Artifact = "03-questions-r1.json"
	answersRound1Artifact   = "04-answers-r1.json"
	questionsRound2Artifact = "03-questions-r2.json"
	answersRound2Artifact   = "04-answers-r2.json"
)

// mergeQuestionsReports merges Round 1 discovery metadata with Round 2's report, keeping
// Round 2's status and <= 5 clarifying questions so 03-questions.json stays Contract-B valid.
func mergeQuestionsReports(r1, r2 *contracts.QuestionsReport) *contracts.QuestionsReport {
	if r1 == nil {
		return r2
	}
	if r2 == nil {
		return r1
	}
	merged := *r2
	merged.AffectedProjects = uniqueStrings(append(append([]string(nil), r1.AffectedProjects...), r2.AffectedProjects...))
	merged.ReferencedPastSpecs = uniqueStrings(append(append([]string(nil), r1.ReferencedPastSpecs...), r2.ReferencedPastSpecs...))

	seenFiles := make(map[string]bool, len(r1.DiscoveredFiles)+len(r2.DiscoveredFiles))
	var files []contracts.DiscoveredFile
	for _, df := range append(append([]contracts.DiscoveredFile(nil), r1.DiscoveredFiles...), r2.DiscoveredFiles...) {
		k := df.Project + "\x00" + df.Path
		if !seenFiles[k] {
			seenFiles[k] = true
			files = append(files, df)
		}
	}
	merged.DiscoveredFiles = files

	seenAssump := make(map[string]int, len(r1.Assumptions))
	assumptions := append([]contracts.Assumption(nil), r1.Assumptions...)
	for idx, a := range assumptions {
		seenAssump[a.ID] = idx
	}
	for _, a := range r2.Assumptions {
		if idx, exists := seenAssump[a.ID]; exists {
			assumptions[idx] = a
		} else {
			seenAssump[a.ID] = len(assumptions)
			assumptions = append(assumptions, a)
		}
	}
	merged.Assumptions = assumptions

	if r1.ImpactMap != nil || r2.ImpactMap != nil {
		im := &contracts.DiscoveryImpactMap{}
		if r1.ImpactMap != nil {
			im.EntryPoints = append(im.EntryPoints, r1.ImpactMap.EntryPoints...)
			im.Callers = append(im.Callers, r1.ImpactMap.Callers...)
			im.DataWrites = append(im.DataWrites, r1.ImpactMap.DataWrites...)
			im.SideEffects = append(im.SideEffects, r1.ImpactMap.SideEffects...)
			im.ContractsTouched = append(im.ContractsTouched, r1.ImpactMap.ContractsTouched...)
		}
		if r2.ImpactMap != nil {
			im.EntryPoints = uniqueStrings(append(im.EntryPoints, r2.ImpactMap.EntryPoints...))
			im.Callers = uniqueStrings(append(im.Callers, r2.ImpactMap.Callers...))
			im.DataWrites = uniqueStrings(append(im.DataWrites, r2.ImpactMap.DataWrites...))
			im.SideEffects = uniqueStrings(append(im.SideEffects, r2.ImpactMap.SideEffects...))
			im.ContractsTouched = uniqueStrings(append(im.ContractsTouched, r2.ImpactMap.ContractsTouched...))
			im.Unknowns = r2.ImpactMap.RemainingUnknowns()
		}
		merged.ImpactMap = im
	}
	return &merged
}

// mergeAnswersReports combines Round 1 and Round 2 operator answers and assumption decisions.
func mergeAnswersReports(r1, r2 *contracts.AnswersReport) *contracts.AnswersReport {
	if r1 == nil {
		return r2
	}
	if r2 == nil {
		return r1
	}
	out := &contracts.AnswersReport{
		SchemaVersion:    r2.SchemaVersion,
		RunID:            r2.RunID,
		AnsweredAt:       r2.AnsweredAt,
		AddedProjects:    uniqueStrings(append(append([]string(nil), r1.AddedProjects...), r2.AddedProjects...)),
		ExtraConstraints: uniqueStrings(append(append([]string(nil), r1.ExtraConstraints...), r2.ExtraConstraints...)),
	}
	seenQ := make(map[string]int, len(r1.Answers))
	for _, a := range r1.Answers {
		seenQ[a.QuestionID] = len(out.Answers)
		out.Answers = append(out.Answers, a)
	}
	for _, a := range r2.Answers {
		if idx, ok := seenQ[a.QuestionID]; ok {
			out.Answers[idx] = a
		} else {
			seenQ[a.QuestionID] = len(out.Answers)
			out.Answers = append(out.Answers, a)
		}
	}
	seenA := make(map[string]int, len(r1.AssumptionDecisions))
	for _, d := range r1.AssumptionDecisions {
		seenA[d.AssumptionID] = len(out.AssumptionDecisions)
		out.AssumptionDecisions = append(out.AssumptionDecisions, d)
	}
	for _, d := range r2.AssumptionDecisions {
		if idx, ok := seenA[d.AssumptionID]; ok {
			out.AssumptionDecisions[idx] = d
		} else {
			seenA[d.AssumptionID] = len(out.AssumptionDecisions)
			out.AssumptionDecisions = append(out.AssumptionDecisions, d)
		}
	}
	return out
}

func uniqueStrings(in []string) []string {
	var out []string
	seen := make(map[string]bool, len(in))
	for _, s := range in {
		t := strings.TrimSpace(s)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// loadImpactReport reads 01-impact.json when available (nil if absent or invalid).
func (s *RunSession) loadImpactReport() *preflight.ImpactReport {
	raw, err := s.engine.deps.Store.ReadArtifact(s.runID, impactJSONArtifact)
	if err != nil {
		return nil
	}
	var rep preflight.ImpactReport
	if json.Unmarshal(raw, &rep) != nil {
		return nil
	}
	return &rep
}

// uncoveredLegacyFilesForSpec returns, per legacy project, modified production files in spec
// that lack a conventional test according to 01-impact.json (falling back to deterministic
// repo inspection when coverage is missing).
func (s *RunSession) uncoveredLegacyFilesForSpec(spec *contracts.Spec, rs *runState) map[string][]string {
	if !rs.policy.LegacyMode || spec == nil {
		return nil
	}
	imp := s.loadImpactReport()
	covByProj := make(map[string]map[string]string)
	if imp != nil {
		for _, pi := range imp.Projects {
			m := make(map[string]string, len(pi.Coverage))
			for _, c := range pi.Coverage {
				m[normalizeScopePath(c.Path)] = c.Test
			}
			covByProj[pi.Project] = m
		}
	}

	charTestPaths := make(map[string]bool, len(spec.Characterization))
	for _, ch := range spec.Characterization {
		charTestPaths[ch.Project+"\x00"+normalizeScopePath(ch.TestPath)] = true
	}

	out := make(map[string][]string)
	for _, cp := range spec.ChangePlan {
		projCfg, ok := s.engine.deps.ProjectsFile.Projects[cp.Project]
		if !ok {
			continue
		}
		if repoDir := rs.projectPaths[cp.Project]; repoDir != "" {
			if manifest, err := config.LoadRepoManifest(repoDir); err == nil && manifest != nil {
				projCfg = config.MergeProjectWithManifest(projCfg, manifest)
			}
		}
		if !projCfg.IsLegacy() || projCfg.EffectiveCharacterizationPolicy() != config.CharacterizationRequired {
			continue
		}
		covMap := covByProj[cp.Project]
		var unseeded []string
		var uncovered []string
		for _, f := range cp.Files {
			if f.Action != "modify" {
				continue
			}
			norm := normalizeScopePath(f.Path)
			if norm == "" || preflight.IsTestFile(norm) || charTestPaths[cp.Project+"\x00"+norm] {
				continue
			}
			if covMap != nil {
				if testPath, known := covMap[norm]; known {
					if testPath == "" {
						uncovered = append(uncovered, norm)
					}
					continue
				}
			}
			unseeded = append(unseeded, norm)
		}
		if len(unseeded) > 0 {
			if repoDir := rs.projectPaths[cp.Project]; repoDir != "" {
				uncovered = append(uncovered, preflight.UncoveredFiles(s.ctx, repoDir, unseeded)...)
			}
		}
		if len(uncovered) > 0 {
			out[cp.Project] = uniqueStrings(uncovered)
		}
	}
	return out
}

// ValidateLegacyCharacterization enforces M25's characterization requirement: in legacy mode,
// every modified file without an existing test (01-impact.json) must be covered by at least
// one entry in spec.Characterization.
func ValidateLegacyCharacterization(spec *contracts.Spec, uncovered map[string][]string) error {
	if spec == nil || len(uncovered) == 0 {
		return nil
	}
	for projID, files := range uncovered {
		covered := make(map[string]bool)
		for _, ch := range spec.CharacterizationFor(projID) {
			for _, c := range ch.Covers {
				covered[normalizeScopePath(c)] = true
			}
		}
		for _, f := range files {
			if !covered[f] {
				return fmt.Errorf("legacy policy (@%s): modified file %q has no test in 01-impact.json; characterization[] entry with test_path and covers containing %q is required", projID, f, f)
			}
		}
	}
	return nil
}

// checkLegacySliceBounds checks whether a Spec on a legacy demand exceeds legacy.max_plan_files
// (default 8) or legacy.max_areas (default 2). Characterization test files do not count against
// the production file slice budget. Returns "" when within bounds.
func (s *RunSession) checkLegacySliceBounds(rs *runState, spec *contracts.Spec) string {
	if !rs.policy.LegacyMode || spec == nil {
		return ""
	}
	maxFiles, maxAreas := s.engine.deps.Config.EffectiveLegacyLimits()
	charTests := make(map[string]bool, len(spec.Characterization))
	for _, ch := range spec.Characterization {
		charTests[ch.Project+"\x00"+normalizeScopePath(ch.TestPath)] = true
	}

	totalFiles := 0
	totalAreas := 0
	for _, cp := range spec.ChangePlan {
		var paths []string
		for _, f := range cp.Files {
			norm := normalizeScopePath(f.Path)
			if norm == "" || charTests[cp.Project+"\x00"+norm] {
				continue
			}
			totalFiles++
			paths = append(paths, norm)
		}
		if repoDir := rs.projectPaths[cp.Project]; repoDir != "" && len(paths) > 0 {
			areas, _ := preflight.LoadAreas(repoDir)
			if len(areas) > 0 {
				matches := preflight.MatchAreas(areas, paths, len(areas)+1)
				totalAreas += len(matches)
			}
		}
	}

	var reasons []string
	if maxFiles > 0 && totalFiles > maxFiles {
		reasons = append(reasons, fmt.Sprintf("%d arquivos no plano (limite legacy.max_plan_files=%d)", totalFiles, maxFiles))
	}
	if maxAreas > 0 && totalAreas > maxAreas {
		reasons = append(reasons, fmt.Sprintf("%d áreas tocadas (limite legacy.max_areas=%d)", totalAreas, maxAreas))
	}
	return strings.Join(reasons, "; ")
}

func legacySliceBounceFeedback(violation string) string {
	return fmt.Sprintf(
		"Política legado (fatias): a Spec excede o orçamento de segurança (%s). Você DEVE dividir em etapas menores: mantenha nesta Spec apenas a 1ª etapa autocontida e verificável dentro dos limites, registrando as etapas seguintes em `non_goals`.",
		violation,
	)
}

// doneWhenCommandsForProject returns executable done_when.verify commands attributed to projID.
func doneWhenCommandsForProject(spec *contracts.Spec, projID string, planned []string) []string {
	if spec == nil {
		return nil
	}
	var out []string
	for _, dw := range spec.VerifiableDoneWhen() {
		target := strings.TrimPrefix(strings.TrimSpace(dw.Project), "@")
		if target == "" {
			for _, p := range planned {
				if strings.Contains(dw.Criterion, "@"+p) {
					target = p
					break
				}
			}
		}
		if target == "" && len(planned) > 0 {
			target = planned[0]
		}
		if target == projID {
			if cmd := strings.TrimSpace(dw.Verify); cmd != "" {
				out = append(out, cmd)
			}
		}
	}
	return out
}

// runProjectCharacterizations executes spec.Characterization for projID in a temporary detached
// worktree at base_sha (copying ONLY the characterization test file) and in workDir (the result).
func (s *RunSession) runProjectCharacterizations(
	projID, workDir string,
	plan contracts.ProjectChangePlan,
	projCfg config.ProjectConfig,
	chars []contracts.CharacterizationSpec,
) ([]contracts.CharacterizationResult, error) {
	if len(chars) == 0 {
		return nil, nil
	}
	repoDir, err := config.ExpandPath(projCfg.Path)
	if err != nil {
		return nil, fmt.Errorf("expand path for @%s: %w", projID, err)
	}
	baseSHA, err := gitops.RefSHA(s.ctx, workDir, "HEAD")
	if err != nil {
		baseSHA, err = gitops.RefSHA(s.ctx, repoDir, "HEAD")
		if err != nil {
			return nil, fmt.Errorf("resolve base_sha for @%s: %w", projID, err)
		}
	}

	tmpRoot, err := os.MkdirTemp("", "bitrail-char-*")
	if err != nil {
		return nil, fmt.Errorf("create characterization temp dir: %w", err)
	}
	defer func() {
		_ = filepath.Walk(tmpRoot, func(p string, info os.FileInfo, werr error) error {
			if werr == nil && info != nil && !info.IsDir() {
				_ = os.Chmod(p, 0o666)
			}
			return nil
		})
		_ = os.RemoveAll(tmpRoot)
	}()

	baseWT := filepath.Join(tmpRoot, projID)
	unlock, err := s.lockShared("gate1", projID, repoLockKey(repoDir), fmt.Sprintf("repositório de @%s (worktree temporário de caracterização)", projID))
	if err != nil {
		return nil, err
	}
	wtErr := gitops.CreateWorktree(s.ctx, repoDir, baseWT, baseSHA)
	unlock()
	if wtErr != nil {
		return nil, fmt.Errorf("create base_sha characterization worktree for @%s: %w", projID, wtErr)
	}
	defer func() {
		if u, lerr := s.lockShared("gate1", projID, repoLockKey(repoDir), fmt.Sprintf("limpeza de caracterização @%s", projID)); lerr == nil {
			_ = gitops.RemoveWorktree(context.Background(), repoDir, baseWT)
			u()
		} else {
			_ = gitops.RemoveWorktree(context.Background(), repoDir, baseWT)
		}
	}()

	// Replicate configured worktree links/dirs so legacy toolchains (e.g. library/Zend) work on base_sha.
	s.linkWorktreeFiles([]string{projID}, map[string]string{projID: repoDir}, map[string]string{projID: baseWT})

	cfg := s.engine.deps.Config
	results := make([]contracts.CharacterizationResult, 0, len(chars))

	for _, ch := range chars {
		relTest := normalizeScopePath(ch.TestPath)
		cmdStr := resolveCharacterizationCommand(ch, plan, projCfg)
		cr := contracts.CharacterizationResult{
			Project:                projID,
			TestPath:               relTest,
			Command:                cmdStr,
			BaseSHA:                baseSHA,
			ExpectedBehaviorChange: append([]string(nil), ch.ExpectedBehaviorChange...),
		}

		srcFile := filepath.Join(workDir, filepath.FromSlash(relTest))
		testBytes, readErr := os.ReadFile(srcFile)
		if readErr != nil {
			cr.BaseExitCode = 1
			cr.ResultExitCode = 1
			cr.Passed = false
			cr.Reason = fmt.Sprintf("characterization test file %q was not created in worktree", relTest)
			results = append(results, cr)
			continue
		}
		if cmdStr == "" {
			cr.BaseExitCode = 1
			cr.ResultExitCode = 1
			cr.Passed = false
			cr.Reason = "no test verification command configured for characterization test"
			results = append(results, cr)
			continue
		}

		dstFile := filepath.Join(baseWT, filepath.FromSlash(relTest))
		_, existedOnBase := os.Stat(dstFile)
		var origBaseBytes []byte
		if existedOnBase == nil {
			origBaseBytes, _ = os.ReadFile(dstFile)
		}
		if err := os.MkdirAll(filepath.Dir(dstFile), 0o755); err != nil {
			return nil, fmt.Errorf("mkdir characterization dir in base_sha worktree: %w", err)
		}
		if err := os.WriteFile(dstFile, testBytes, 0o644); err != nil {
			return nil, fmt.Errorf("copy characterization test %s to base_sha worktree: %w", relTest, err)
		}

		baseCtx, cancelBase := context.WithTimeout(s.ctx, cfg.Guardrails.CheckTimeout())
		baseOut := s.engine.deps.CheckRunner.RunCheck(baseCtx, baseWT, cmdStr)
		cancelBase()

		// Restore baseWT to pure base_sha before any subsequent characterization entry runs.
		if existedOnBase == nil {
			_ = os.WriteFile(dstFile, origBaseBytes, 0o644)
		} else {
			_ = os.Remove(dstFile)
		}

		resCtx, cancelRes := context.WithTimeout(s.ctx, cfg.Guardrails.CheckTimeout())
		resOut := s.engine.deps.CheckRunner.RunCheck(resCtx, workDir, cmdStr)
		cancelRes()

		cr.BaseExitCode = baseOut.ExitCode
		cr.BaseOutputTail = baseOut.OutputTail
		cr.ResultExitCode = resOut.ExitCode
		cr.ResultOutputTail = resOut.OutputTail
		cr.Passed, cr.Reason = evaluateCharacterizationOutcome(baseSHA, baseOut, resOut, ch.ExpectedBehaviorChange)
		results = append(results, cr)
	}
	return results, nil
}

func resolveCharacterizationCommand(ch contracts.CharacterizationSpec, plan contracts.ProjectChangePlan, projCfg config.ProjectConfig) string {
	if c := strings.TrimSpace(ch.Command); c != "" {
		return c
	}
	if c := strings.TrimSpace(projCfg.Checks["test"]); c != "" {
		return c
	}
	cmds := gate1Commands(plan, projCfg)
	for _, c := range cmds {
		lc := strings.ToLower(c)
		if strings.Contains(lc, "test") || strings.Contains(lc, "phpunit") || strings.Contains(lc, "pytest") || strings.Contains(lc, "jest") || strings.Contains(lc, "vitest") {
			return strings.TrimSpace(c)
		}
	}
	if len(cmds) > 0 {
		return strings.TrimSpace(cmds[0])
	}
	return ""
}

var (
	goFailTestRe  = regexp.MustCompile(`(?m)^--- FAIL:\s+(\S+)`)
	phpUnitFailRe = regexp.MustCompile(`(?m)^\d+\)\s+([A-Za-z0-9_\\]+::[A-Za-z0-9_]+)`)
	compileFailRe = regexp.MustCompile(`(?i)(syntax error|parse error|cannot find package|build failed|undefined:|compilation failed)`)
)

func evaluateCharacterizationOutcome(baseSHA string, baseOut, resOut CheckResult, expectedChange []string) (bool, string) {
	if resOut.ExitCode != 0 {
		return false, fmt.Sprintf("characterization test failed on result worktree (exit %d)", resOut.ExitCode)
	}
	if baseOut.ExitCode == 0 {
		return true, ""
	}
	var expected []string
	for _, e := range expectedChange {
		if t := strings.TrimSpace(e); t != "" {
			expected = append(expected, t)
		}
	}
	if len(expected) == 0 {
		return false, fmt.Sprintf("characterization test failed on base_sha %s (exit %d) without expected_behavior_change", short(baseSHA), baseOut.ExitCode)
	}
	if !matchesExpectedBehaviorChange(baseOut.OutputTail, expected) {
		return false, fmt.Sprintf("characterization test failed on base_sha %s (exit %d) outside expected_behavior_change", short(baseSHA), baseOut.ExitCode)
	}
	return true, "base_sha failure matched expected_behavior_change"
}

func matchesExpectedBehaviorChange(output string, expected []string) bool {
	if strings.TrimSpace(output) == "" {
		return false
	}
	// Reject compile/syntax errors unless explicitly named in expected_behavior_change.
	if compileFailRe.MatchString(output) && !anySubstringCI(output, expected) {
		return false
	}
	var failedNames []string
	for _, m := range goFailTestRe.FindAllStringSubmatch(output, -1) {
		failedNames = append(failedNames, m[1])
	}
	for _, m := range phpUnitFailRe.FindAllStringSubmatch(output, -1) {
		failedNames = append(failedNames, m[1])
	}
	if len(failedNames) > 0 {
		for _, fn := range failedNames {
			if !matchesAnyExpectedName(fn, expected) {
				return false
			}
		}
		return true
	}
	return anySubstringCI(output, expected)
}

func matchesAnyExpectedName(failedName string, expected []string) bool {
	lf := strings.ToLower(failedName)
	for _, e := range expected {
		le := strings.ToLower(e)
		if strings.Contains(lf, le) || strings.Contains(le, lf) {
			return true
		}
	}
	return false
}

func anySubstringCI(haystack string, needles []string) bool {
	lh := strings.ToLower(haystack)
	for _, n := range needles {
		if ln := strings.ToLower(strings.TrimSpace(n)); ln != "" && strings.Contains(lh, ln) {
			return true
		}
	}
	return false
}
