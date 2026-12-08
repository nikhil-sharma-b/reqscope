package project

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Scenario bindings identify both the producer step and its named extraction.
type ScenarioBinding struct {
	StepID  string `json:"stepId" yaml:"stepId"`
	Extract string `json:"extract" yaml:"extract"`
}

// A step sends a saved request (caseId) or its own request, made from an
// endpoint and kept in the scenario file.
type ScenarioStep struct {
	ID             string                      `json:"id" yaml:"id"`
	Name           string                      `json:"name,omitempty" yaml:"name,omitempty"`
	CaseID         string                      `json:"caseId,omitempty" yaml:"caseId,omitempty"`
	Request        *RequestDraft               `json:"request,omitempty" yaml:"request,omitempty"`
	Overrides      map[string]string           `json:"overrides,omitempty" yaml:"overrides,omitempty"`
	SecretExtracts map[string]SecretExtraction `json:"secretExtracts,omitempty" yaml:"secretExtracts,omitempty"`
	Extracts       map[string]string           `json:"extracts,omitempty" yaml:"extracts,omitempty"`
	Bindings       map[string]ScenarioBinding  `json:"bindings,omitempty" yaml:"bindings,omitempty"`
}
type Scenario struct {
	ID                string         `json:"id" yaml:"id"`
	Name              string         `json:"name" yaml:"name"`
	ContinueOnFailure bool           `json:"continueOnFailure,omitempty" yaml:"continueOnFailure,omitempty"`
	Steps             []ScenarioStep `json:"steps" yaml:"steps"`
}
type ScenarioResource struct {
	Scenario `yaml:",inline"`
	Revision string `json:"revision" yaml:"-"`
}

func ValidateScenario(s Scenario) error {
	if !validID(s.ID) || strings.TrimSpace(s.Name) == "" || len(s.Steps) == 0 {
		return Fail("invalid_input", "scenario requires a UUID id, nonempty name and ordered steps; nested scenarios, loops and scripts are unsupported")
	}
	seen := map[string]ScenarioStep{}
	for _, step := range s.Steps {
		if strings.TrimSpace(step.ID) == "" || (step.Request == nil) == (step.CaseID == "") || step.CaseID != "" && !validID(step.CaseID) {
			return Fail("invalid_input", "steps require a unique id and either a caseId or their own request; nested scenarios, loops and scripts are unsupported")
		}
		if step.Request != nil {
			if strings.TrimSpace(step.Name) == "" {
				return Fail("invalid_input", "a step with its own request needs a name")
			}
			if err := validateStoredRequest(*step.Request); err != nil {
				return err
			}
		}
		if _, ok := seen[step.ID]; ok {
			return Fail("invalid_input", "duplicate scenario step id")
		}
		for name, extraction := range step.SecretExtracts {
			if !secretName.MatchString(name) || !validPointer(extraction.Pointer) || len(extraction.Destinations) == 0 {
				return Fail("invalid_input", "secret extraction requires a name, JSON Pointer and destinations")
			}
			if _, ok := step.Extracts[name]; ok {
				return Fail("invalid_input", "extraction names must be unique")
			}
			for _, b := range extraction.Destinations {
				if b.Kind != extraction.Destinations[0].Kind {
					return Fail("invalid_input", "all extraction destinations must use the same authentication kind")
				}
				if err := validateExtractionDestination(b); err != nil {
					return err
				}
			}
		}
		for name, pointer := range step.Extracts {
			if strings.TrimSpace(name) == "" || !validPointer(pointer) {
				return Fail("invalid_input", "invalid ordinary JSON Pointer extraction")
			}
		}
		for name, b := range step.Bindings {
			producer, ok := seen[b.StepID]
			if strings.TrimSpace(name) == "" || !ok {
				return Fail("invalid_input", "bindings must reference an earlier producer step")
			}
			_, ordinary := producer.Extracts[b.Extract]
			if _, secret := producer.SecretExtracts[b.Extract]; !ordinary && !secret {
				return Fail("invalid_input", "binding references an undeclared producer extract")
			}
		}
		seen[step.ID] = step
	}
	return nil
}
func scenarios(root string) ([]ScenarioResource, error) {
	if _, err := load(root); err != nil {
		return nil, err
	}
	if err := safePath(root, "scenarios"); err != nil {
		return nil, err
	}
	paths, err := filepath.Glob(filepath.Join(root, "scenarios", "*.yaml"))
	if err != nil {
		return nil, err
	}
	result := []ScenarioResource{}
	for _, path := range paths {
		if err := safePath(root, filepath.Join("scenarios", filepath.Base(path))); err != nil {
			return nil, err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var s Scenario
		if err := Decode(b, &s); err != nil {
			return nil, err
		}
		if err := ValidateScenario(s); err != nil {
			return nil, err
		}
		if filepath.Base(path) != s.ID+".yaml" {
			return nil, Fail("invalid_input", "scenario filename must match its immutable ID")
		}
		result = append(result, ScenarioResource{s, Digest(b)})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Name != result[j].Name {
			return result[i].Name < result[j].Name
		}
		return result[i].ID < result[j].ID
	})
	return result, nil
}
func Scenarios(root string) (result []ScenarioResource, err error) {
	err = locked(root, func() error { var e error; result, e = scenarios(root); return e })
	return
}
func resolveScenario(items []ScenarioResource, selector string) (ScenarioResource, error) {
	for _, s := range items {
		if s.ID == selector {
			return s, nil
		}
	}
	var matches []ScenarioResource
	for _, s := range items {
		if s.Name == selector {
			matches = append(matches, s)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return ScenarioResource{}, Fail("ambiguous_resource", "scenario name is ambiguous; select its UUID")
	}
	return ScenarioResource{}, Fail("not_found", "scenario not found")
}
func GetScenario(root, selector string) (ScenarioResource, error) {
	items, err := Scenarios(root)
	if err != nil {
		return ScenarioResource{}, err
	}
	return resolveScenario(items, selector)
}
func validateScenarioCases(s Scenario, items []CaseResource) error {
	for _, step := range s.Steps {
		if step.Request != nil {
			continue
		}
		if _, err := resolveCase(items, step.CaseID); err != nil {
			return Fail("not_found", "scenario step references a missing case")
		}
	}
	return nil
}
func SaveScenario(root string, s Scenario, revision string, preview bool) (result ScenarioResource, err error) {
	err = locked(root, func() error {
		if err := ValidateScenario(s); err != nil {
			return err
		}
		items, err := cases(root)
		if err != nil {
			return err
		}
		if err := validateScenarioCases(s, items); err != nil {
			return err
		}
		b, err := yaml.Marshal(s)
		if err != nil {
			return err
		}
		result = ScenarioResource{s, Digest(b)}
		return commit(root, []Change{{Path: filepath.Join("scenarios", s.ID+".yaml"), ExpectedRevision: revision, Content: b}}, preview)
	})
	return
}
func DeleteScenario(root, selector, revision string, preview bool) (result map[string]any, err error) {
	err = locked(root, func() error {
		items, err := scenarios(root)
		if err != nil {
			return err
		}
		s, err := resolveScenario(items, selector)
		if err != nil {
			return err
		}
		if revision == "" {
			return Fail("invalid_input", "delete requires expected revision")
		}
		result = map[string]any{"id": s.ID, "preview": preview}
		return commit(root, []Change{{Path: filepath.Join("scenarios", s.ID+".yaml"), ExpectedRevision: revision, Delete: true}}, preview)
	})
	return
}

// CaseReferences lets adapters show affected scenarios before a shared case edit.
func CaseReferences(root, id string) (result []string, err error) {
	err = locked(root, func() error { var e error; result, e = caseReferences(root, id); return e })
	return
}

type scenarioInput struct {
	step     ScenarioStep
	source   CaseResource
	endpoint *Endpoint
}
type ScenarioRun struct {
	resource ScenarioResource
	inputs   []scenarioInput
}

// SnapshotScenario captures all source cases and contracts under the workspace lock.
func SnapshotScenario(root, selector string) (run *ScenarioRun, err error) {
	err = locked(root, func() error {
		items, err := scenarios(root)
		if err != nil {
			return err
		}
		s, err := resolveScenario(items, selector)
		if err != nil {
			return err
		}
		cs, err := cases(root)
		if err != nil {
			return err
		}
		if err := validateScenarioCases(s.Scenario, cs); err != nil {
			return err
		}
		specs, err := specifications(root)
		if err != nil {
			return err
		}
		run = &ScenarioRun{resource: s}
		for _, step := range s.Steps {
			input := scenarioInput{step: step, source: step.source(cs)}
			c := input.source
			if c.Request.EndpointID != "" {
				for _, spec := range specs {
					for _, ep := range spec.Endpoints {
						if ep.ID == c.Request.EndpointID {
							copy := ep
							input.endpoint = &copy
						}
					}
				}
				if input.endpoint == nil {
					return Fail("not_found", "scenario case references a disconnected endpoint")
				}
			}
			run.inputs = append(run.inputs, input)
		}
		return nil
	})
	return
}

// source is what a step sends: its saved request, or its own request as an
// unsaved one whose revision is its content.
func (step ScenarioStep) source(cs []CaseResource) CaseResource {
	if step.Request == nil {
		c, _ := resolveCase(cs, step.CaseID)
		return c
	}
	b, _ := json.Marshal(step.Request)
	return CaseResource{Case: Case{Name: step.Name, Request: CloneDraft(*step.Request)}, Revision: Digest(b)}
}

func CheckScenario(root, selector string) (ScenarioResource, error) {
	run, err := SnapshotScenario(root, selector)
	if err != nil {
		return ScenarioResource{}, err
	}
	return run.resource, nil
}

type ScenarioStepReport struct {
	ID             string   `json:"id"`
	CaseID         string   `json:"caseId"`
	CaseRevision   string   `json:"caseRevision"`
	ContractDigest string   `json:"contractDigest,omitempty"`
	Outcome        string   `json:"outcome"`
	Reason         string   `json:"reason,omitempty"`
	Error          *Error   `json:"error,omitempty"`
	Exchange       Exchange `json:"exchange"`
}
type ScenarioReport struct {
	// Values holds what each passed step extracted, protected values
	// included, so a later run can start from a failed step. It is never
	// written out.
	Values         map[string]map[string]string `json:"-"`
	TotalSteps     int                          `json:"totalSteps"`
	StepsTruncated bool                         `json:"stepsTruncated"`
	RunID          string                       `json:"runId,omitempty"`
	ScenarioID     string                       `json:"scenarioId"`
	Revision       string                       `json:"revision"`
	Successful     bool                         `json:"successful"`
	Steps          []ScenarioStepReport         `json:"steps"`
}

// Confirm is called before each actual production send. Returning an error ends the run.
// Progress hears each step's state as it changes. Stop is asked before each
// step; once it says true, no further step is sent. From starts the run at a
// step, reusing the values earlier steps passed last time from Reuse.
type ScenarioOptions struct {
	SendOptions
	Confirm  func(context.Context, PreparedRequest) (string, error)
	Progress func(ScenarioProgress)
	Stop     func() bool
	From     string
	Reuse    map[string]map[string]string
}

// ScenarioProgress is one step's state during a run: reused, sending,
// passed, failed or skipped, with the response status once it has one.
type ScenarioProgress struct {
	Index      int
	StepID     string
	State      string
	Status     int
	DurationMS int64
}

func RunScenario(ctx context.Context, root, env, selector string, opts ScenarioOptions) (ScenarioReport, error) {
	run, err := SnapshotScenario(root, selector)
	if err != nil {
		return ScenarioReport{}, err
	}
	return run.Run(ctx, root, env, opts)
}
func (run *ScenarioRun) Run(ctx context.Context, root, env string, opts ScenarioOptions) (report ScenarioReport, err error) {
	started := time.Now().UTC()
	report = ScenarioReport{TotalSteps: len(run.inputs), ScenarioID: run.resource.ID, Revision: run.resource.Revision, Successful: true, Steps: []ScenarioStepReport{}}
	c := opts.Credentials
	if c == nil {
		c = DefaultCredentials
	}
	parent := c
	c = c.forRun()
	defer c.releaseRun(parent)
	defer func() {
		if err != nil {
			report.Successful = false
		}
		unrecorded := map[string]bool{}
		// Steps rejected before send, including dependency skips, need evidence too.
		// Transport attempts already recorded their exchange in send.
		if report.RunID != "" {
			for i := range report.Steps {
				step := &report.Steps[i]
				if step.Exchange.RunID != "" {
					continue
				}
				step.Exchange.RunID = newRunID()
				unrecorded[step.Exchange.RunID] = true
				step.Exchange.CaseID = step.CaseID
				step.Exchange.Transport = "not-started"
			}
		}
		b, e := json.Marshal(report)
		if e == nil {
			_ = json.Unmarshal(c.SanitizeJSON(b), &report)
		}
		err = c.SanitizeError(err)
		if report.RunID != "" {
			for _, step := range report.Steps {
				if !unrecorded[step.Exchange.RunID] {
					continue
				}
				message := step.Reason
				if step.Error != nil {
					message = step.Error.Message
				}
				evidence := Run{ID: step.Exchange.RunID, CaseID: step.CaseID,
					ScenarioRunID: report.RunID, StepID: step.ID, Environment: c.Sanitize(env),
					StartedAt: started, InputDigest: step.CaseRevision, ContractDigest: step.ContractDigest,
					Outcome: step.Outcome, Error: message, Response: step.Exchange}
				if e := c.recordRun(root, evidence); e != nil {
					report.Successful = false
					err = errors.Join(err, Fail("storage_error", "could not record scenario step history"))
				}
			}
			outcome := "completed"
			message := ""
			if err != nil {
				outcome = "failed"
				message = err.Error()
			}
			record := Run{ScenarioID: report.ScenarioID, ID: report.RunID, Environment: c.Sanitize(env), StartedAt: started,
				InputDigest: run.resource.Revision, Outcome: outcome, Error: message, Scenario: &report}
			if e := c.recordRun(root, record); e != nil {
				report.Successful = false
				err = errors.Join(err, Fail("storage_error", "could not record scenario history"))
			}
		}
	}()
	if err := c.Refresh(root); err != nil {
		return report, err
	}
	// Denial before execution keeps exit code 4; later failures belong to the scenario.
	if !opts.Interactive && strings.TrimSpace(env) == "" {
		return report, Fail("access_denied", "every CLI network run requires explicit --env")
	}
	review, err := ReviewAccess(root, env)
	if err != nil {
		return report, err
	}
	if !opts.Interactive {
		for module, target := range review.BaseURLs {
			if _, err := CheckCLIAccess(root, env, module, target); err != nil {
				return report, err
			}
		}
	}
	if err := run.checkExtractionApproval(root, env); err != nil {
		return report, err
	}
	report.RunID = newRunID()
	values := map[string]map[string]string{}
	report.Values = values
	outcomes := map[string]string{}
	stopped := false
	cancelled := false
	halted := false
	progress := func(i int, state string, ex Exchange) {
		if opts.Progress != nil {
			opts.Progress(ScenarioProgress{Index: i, StepID: run.inputs[i].step.ID, State: state, Status: ex.Status, DurationMS: ex.DurationMS})
		}
	}
	reusing := opts.From != ""
	if reusing {
		found := false
		for _, input := range run.inputs {
			found = found || input.step.ID == opts.From
		}
		if !found {
			return report, Fail("not_found", "step %s is no longer in the scenario", opts.From)
		}
		for _, input := range run.inputs {
			if input.step.ID == opts.From {
				break
			}
			if _, ok := opts.Reuse[input.step.ID]; !ok {
				return report, Fail("invalid_input", "step %s has no values from the last run; run all steps", input.step.ID)
			}
		}
	}
	executionStarted := false
	var preExecutionDenial *Error
	for index, input := range run.inputs {
		step := input.step
		item := ScenarioStepReport{ID: step.ID, CaseID: input.source.ID, CaseRevision: input.source.Revision, Outcome: "skipped"}
		if input.endpoint != nil {
			b, _ := json.Marshal(input.endpoint)
			item.ContractDigest = Digest(b)
		}
		if reusing && step.ID == opts.From {
			reusing = false
		}
		if reusing {
			item.Outcome, item.Reason = "reused", "values reused from the last run"
			values[step.ID] = opts.Reuse[step.ID]
			outcomes[step.ID] = "passed"
			report.Steps = append(report.Steps, item)
			progress(index, "reused", item.Exchange)
			continue
		}
		if ctx.Err() != nil {
			cancelled = true
			stopped = true
		}
		if !stopped && opts.Stop != nil && opts.Stop() {
			cancelled, halted, stopped = true, true, true
		}
		if stopped {
			item.Reason = "scenario stopped after failure"
			if cancelled {
				item.Reason = "scenario cancelled"
			}
			if halted {
				item.Reason = "not sent: stopped"
			}
		} else {
			for _, binding := range step.Bindings {
				if outcomes[binding.StepID] != "passed" {
					item.Reason = "producer step " + binding.StepID + " did not pass"
					break
				}
			}
		}
		if item.Reason != "" {
			outcomes[step.ID] = "skipped"
			report.Steps = append(report.Steps, item)
			report.Successful = false
			progress(index, "skipped", item.Exchange)
			continue
		}
		variables := map[string]string{}
		for k, v := range opts.Variables {
			variables[k] = v
		}
		for k, v := range step.Overrides {
			variables[k] = v
		}
		for k, b := range step.Bindings {
			variables[k] = values[b.StepID][b.Extract]
		}
		sendOpts := opts.SendOptions
		sendOpts.scenarioRunID = report.RunID
		sendOpts.stepID = step.ID
		sendOpts.Variables = variables
		sendOpts.Validation = input.source.Validation
		sendOpts.Credentials = c
		sendOpts.Confirmation = ""
		secretValues := map[string]string{}
		if len(step.SecretExtracts) > 0 {
			sendOpts.captureResponse = func(ex *Exchange) error { return c.captureSecrets(step, ex, secretValues) }
		}
		d := CloneDraft(input.source.Request)
		// A contract snapshot is used for construction and checks; access stays live.
		var stepErr error
		confirmationFailed := false
		if opts.Confirm != nil {
			sendOpts.confirmRedirect = func(ctx context.Context, p PreparedRequest) (string, error) {
				fingerprint, err := opts.Confirm(ctx, p)
				confirmationFailed = err != nil || fingerprint != p.Fingerprint
				return fingerprint, err
			}
		}
		if e := run.checkExtractionApproval(root, env); e != nil {
			return report, e
		}
		p, e := prepareScenarioRequest(root, env, d, sendOpts, input.endpoint)
		if e != nil {
			stepErr = e
		} else if p.Classification == "production" && opts.Interactive {
			if opts.Confirm == nil {
				stepErr = Fail("access_denied", "production scenario send requires per-step confirmation")
			} else {
				sendOpts.Confirmation, stepErr = opts.Confirm(ctx, p)
				confirmationFailed = stepErr != nil || sendOpts.Confirmation != p.Fingerprint
			}
		}
		if stepErr == nil {
			sendOpts.CaseID = input.source.ID
			progress(index, "sending", item.Exchange)
			item.Exchange, stepErr = send(ctx, root, env, d, sendOpts, input.endpoint, true)
		}
		if item.Exchange.Transport == "completed" || item.Exchange.Transport == "failed" {
			executionStarted = true
		}
		item.Exchange.CaseID = input.source.ID
		item.Exchange.Draft = false
		extracted := secretValues
		if stepErr == nil && len(step.Extracts) > 0 {
			body, e := jsonValue(item.Exchange.Body)
			for name, pointer := range step.Extracts {
				value, ok := pointerValue(body, pointer)
				if e != nil || !ok || item.Exchange.Truncated || item.Exchange.Binary || item.Exchange.BodyWithheld {
					stepErr = Fail("extraction_failed", "ordinary JSON Pointer extraction unavailable")
					break
				}
				var text string
				if s, ok := value.(string); ok {
					text = s
				} else {
					b, _ := json.Marshal(value)
					text = string(b)
				}
				// Sanitized authentication fields are not ordinary scenario inputs.
				if strings.Contains(text, "[REDACTED]") || strings.Contains(text, "{{secret:") {
					stepErr = Fail("extraction_failed", "protected response values require secure extraction")
					break
				}
				extracted[name] = text
			}
		}
		item.Outcome = "passed"
		if stepErr != nil {
			item.Outcome = "failed"
			report.Successful = false
			var pe *Error
			if errors.As(c.SanitizeError(stepErr), &pe) {
				item.Error = pe
			} else {
				item.Error = &Error{Code: "storage_error", Message: "scenario execution failed"}
			}
			if item.Error.Code == "cancelled" || ctx.Err() != nil {
				cancelled = true
				if item.Exchange.Transport == "" || item.Exchange.Transport == "not-started" {
					item.Outcome = "skipped"
					item.Reason = "scenario cancelled before send"
				}
			}
			if !executionStarted && (item.Error.Code == "access_denied" || item.Error.Code == "credential_unavailable") {
				preExecutionDenial = item.Error
			}
			stopped = cancelled || confirmationFailed || preExecutionDenial != nil || !run.resource.ContinueOnFailure
		} else {
			values[step.ID] = extracted
		}
		outcomes[step.ID] = item.Outcome
		report.Steps = append(report.Steps, item)
		progress(index, item.Outcome, item.Exchange)
	}
	if halted {
		return report, Fail("cancelled", "scenario stopped")
	}
	if cancelled {
		return report, Fail("cancelled", "scenario cancelled")
	}
	if preExecutionDenial != nil {
		return report, preExecutionDenial
	}
	if !report.Successful {
		return report, Fail("scenario_failed", "scenario has failed or skipped mandatory steps")
	}
	return report, nil
}
func prepareScenarioRequest(root, env string, d RequestDraft, opts SendOptions, endpoint *Endpoint) (PreparedRequest, error) {
	d = CloneDraft(d)
	if d.Variables == nil {
		d.Variables = map[string]string{}
	}
	for k, v := range opts.Variables {
		d.Variables[k] = v
	}
	p, err := prepareRequestSnapshot(root, env, d, opts.Interactive, endpoint, true, opts.Credentials)
	p.URL = opts.Credentials.Sanitize(p.URL)
	return p, opts.Credentials.SanitizeError(err)
}

// Scenario is the scenario as the run snapshotted it.
func (run *ScenarioRun) Scenario() ScenarioResource { return run.resource }
