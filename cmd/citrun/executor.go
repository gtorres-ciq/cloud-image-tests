// cmd/citrun/executor.go
package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"

	imagetest "github.com/GoogleCloudPlatform/cloud-image-tests"
	"github.com/jstemmer/go-junit-report/v2/junit"
)

const (
	ClassPass     = "pass"
	ClassFail     = "fail"
	ClassStockout = "stockout"
	ClassQuota    = "quota"
	ClassTimeout  = "timeout"
	ClassError    = "error"
	ClassInfra    = "infra"
)

const hardTimeoutSlack = 10 * time.Minute

// vmMetadataMountDir is where VM metadata source files are bind-mounted
// (read-only) inside the manager container. Kept outside /curpath (the job
// dir) so credentials never land in the run dir that gets uploaded/archived.
const vmMetadataMountDir = "/run/cit-vm-metadata"

type Result struct {
	Classification, Detail string
}

type Executor interface {
	Run(ctx context.Context, job Job, zone, jobDir string) Result
}

type DockerExecutor struct {
	Project, RunID, CredsDir, Image string
	// CustomStartupScript is a path to a file copied into each job dir and
	// passed to the manager via -custom_startup_script (e.g. the kernel-test
	// startup script that updates test VMs to the kernel-under-test).
	CustomStartupScript string
	// VMMetadataFiles maps metadata keys to host file paths. Each file is
	// bind-mounted read-only at vmMetadataMountDir/<key> (never copied into
	// the job dir) and passed to the manager via -vm_metadata_file
	// <key>=vmMetadataMountDir/<key>, which stages the content as instance
	// metadata under <key> on every test VM.
	VMMetadataFiles map[string]string
	// VMScopes are extra OAuth access scopes passed to the manager via
	// repeated -vm_scope flags; the manager appends them to every test VM.
	VMScopes []string
}

// newDockerExecutor returns an executor with CredsDir set when user ADC
// credentials exist. With no ADC file, CredsDir is left empty and
// buildDockerArgs omits the creds mount so the manager authenticates via the
// GCE metadata server (requires running on an instance with a service
// account that can create the test resources).
func newDockerExecutor(project, runID, image, customStartup string, vmMeta map[string]string, vmScopes []string) *DockerExecutor {
	home, err := userHome()
	if err == nil {
		adc := filepath.Join(home, ".config", "gcloud", "application_default_credentials.json")
		if _, statErr := os.Stat(adc); statErr == nil {
			return &DockerExecutor{Project: project, RunID: runID,
				CredsDir: filepath.Dir(adc), Image: image, CustomStartupScript: customStartup,
				VMMetadataFiles: vmMeta, VMScopes: vmScopes}
		}
	}
	log.Print("no ADC credentials found; using GCE metadata server auth " +
		"(requires an instance service account with compute+storage access)")
	return &DockerExecutor{Project: project, RunID: runID, Image: image,
		CustomStartupScript: customStartup, VMMetadataFiles: vmMeta, VMScopes: vmScopes}
}

func containerName(runID, jobID string) string {
	return "citrun-" + runID + "-" + jobID
}

func buildDockerArgs(d *DockerExecutor, job Job, zone, jobDir string) []string {
	if absolute, err := filepath.Abs(jobDir); err == nil {
		jobDir = absolute
	}
	args := []string{"run", "--rm", "--name", containerName(d.RunID, job.ID),
		"-v", jobDir + ":/curpath:z",
		// Serial-log policy inside manager: CIT_SERIAL_ONCE=1 (default) does
		// one serial capture+upload per VM at VM stop instead of daisy's
		// every-3s full-log rewrite (measured ~83 GB/hour upload at 30
		// containers). Propagate the host's setting so it's toggleable, and
		// point ARTIFACTS at the jobDir so the serial log lands next to
		// junit.xml on the host.
		"-e", "CIT_SERIAL_ONCE=" + os.Getenv("CIT_SERIAL_ONCE"),
		"-e", "ARTIFACTS=/curpath"}
	if d.CredsDir != "" {
		// User ADC credentials mounted from the host.
		args = append(args,
			"-v", d.CredsDir+":/creds:z",
			"-e", "GOOGLE_APPLICATION_CREDENTIALS=/creds/application_default_credentials.json")
	} else {
		// Metadata-server auth: 169.254.169.254 is link-local on the host
		// network and unreachable from podman's bridge, so join it. The
		// manager container opens no listening ports.
		args = append(args, "--network", "host")
	}
	for _, key := range imagetest.SortedVMMetadataKeys(d.VMMetadataFiles) {
		src := d.VMMetadataFiles[key]
		if absolute, err := filepath.Abs(src); err == nil {
			src = absolute
		}
		args = append(args, "-v", src+":"+vmMetadataMountDir+"/"+key+":ro,z")
	}
	args = append(args,
		d.Image,
		"--project", d.Project,
		"--filter", "^("+job.Suite+")$",
		"--zones", zone,
		"--images", job.Image,
		"--parallel_count", "1",
		"--out_path", "/curpath/junit.xml",
		"--timeout", time.Duration(job.Timeout).String(),
	)
	switch {
	case job.Suite == "shapevalidation":
		args = append(args, "-shapevalidation_test_filter", "^"+job.Family+"$")
	case job.Arch == "arm64":
		args = append(args, "-arm64_shape="+job.Shape)
	default:
		args = append(args, "-x86_shape="+job.Shape)
	}
	if d.CustomStartupScript != "" {
		args = append(args, "-custom_startup_script", "/curpath/startup.sh")
	}
	// Sorted so generated args are deterministic (tests, job.log diffs).
	for _, key := range imagetest.SortedVMMetadataKeys(d.VMMetadataFiles) {
		args = append(args, "-vm_metadata_file", key+"="+vmMetadataMountDir+"/"+key)
	}
	for _, scope := range d.VMScopes {
		args = append(args, "-vm_scope", scope)
	}
	args = append(args, job.ManagerArgs...)
	return args
}

// Same codes the manager's own retry matches (testworkflow.go:1564-1566),
// plus GCE API rate limiting ("Rate exceeded", "Rate Limit Exceeded", gRPC
// ResourceExhausted, HTTP 429). Without this, a rate-limited run classifies
// as a 2-strike error instead of a 4-strike quota hit with region cooldown.
// Bare "429" is deliberately not matched: junit duration fields like
// time="1.429" would false-positive and mask real failures.
var (
	stockoutRe = regexp.MustCompile(`ZONE_RESOURCE_POOL_EXHAUSTED|INSUFFICIENT_CAPACITY|RESOURCE_POOL_EXHAUSTED`)
	quotaRe    = regexp.MustCompile(`(?i)QUOTA_EXCEEDED|RATE.?EXCEEDED|RATE.?LIMIT|HTTP.?429|RESOURCE_EXHAUSTED`)
	apiErrRe   = regexp.MustCompile(
		`googleapi: Error \d{3}|resourceInUseByAnotherResource|HttpErrorStatusCode:\d{3}|` +
			`SERVICE UNAVAILABLE|googleapi: got HTTP response code 5\d\d|http2: server sent GOAWAY`)
)

func firstMatch(b []byte, re *regexp.Regexp) string {
	if loc := re.FindIndex(b); loc != nil {
		// Preserve quota metric, limit and location, which often follow the code.
		end := loc[1] + 1024
		if end > len(b) {
			end = len(b)
		}
		detail := b[loc[0]:end]
		// JUnit embeds the error in CDATA or a failure body. Do not include
		// following testcases when retaining more diagnostic context.
		for _, boundary := range []string{"]]>", "</failure>", "</error>"} {
			if i := bytes.Index(detail, []byte(boundary)); i >= 0 {
				detail = detail[:i]
			}
		}
		return string(bytes.TrimSpace(detail))
	}
	return ""
}

// allFailureBlocksMatch splits junit.xml on each <failure element and reports
// whether every failure block (from its <failure tag to the next failure or
// end of document) contains a match of re. Testcases without a failure
// contribute no block, so they cannot mask an infra classification.
func allFailureBlocksMatch(junit []byte, re *regexp.Regexp) bool {
	idx := bytes.Split(junit, []byte("<failure"))
	blocks := idx[1:]
	if len(blocks) == 0 {
		return false
	}
	for _, b := range blocks {
		if !re.Match(b) {
			return false
		}
	}
	return true
}

func classifyResult(runErr error, jobDir string, timedOut bool) Result {
	junit, _ := os.ReadFile(filepath.Join(jobDir, "junit.xml"))
	logb, _ := os.ReadFile(filepath.Join(jobDir, "job.log"))
	if timedOut {
		return Result{ClassTimeout, "hard timeout backstop hit"}
	}
	if len(junit) > 0 {
		if !bytes.Contains(junit, []byte("<failure")) {
			return Result{ClassPass, ""}
		}
		if quotaRe.Match(junit) {
			return Result{ClassQuota, firstMatch(junit, quotaRe)}
		}
		if stockoutRe.Match(junit) {
			return Result{ClassStockout, firstMatch(junit, stockoutRe)}
		}
		// Infra only when EVERY failure block is an API error; one genuine
		// assertion failure anywhere keeps the job a real failure.
		if allFailureBlocksMatch(junit, apiErrRe) {
			return Result{ClassInfra, firstMatch(junit, apiErrRe)}
		}
		return Result{ClassFail, ""}
	}
	if quotaRe.Match(logb) {
		return Result{ClassQuota, firstMatch(logb, quotaRe)}
	}
	if stockoutRe.Match(logb) {
		return Result{ClassStockout, firstMatch(logb, stockoutRe)}
	}
	detail := "no junit produced"
	if runErr != nil {
		detail = fmt.Sprintf("no junit produced: %v", runErr)
	}
	return Result{ClassError, detail}
}

// infraClasses are the classifications whose junit.xml failures are not
// genuine test failures: the job died before/while the VM ran, so every
// testcase failed with the same API error. Their junit failures are rewritten
// to skipped so junit consumers (Jenkins) count only real failures.
var infraClasses = map[string]bool{
	ClassStockout: true,
	ClassQuota:    true,
	ClassInfra:    true,
}

// markInfraSkipped rewrites jobDir/junit.xml for infra-classified jobs,
// converting each <failure> to <skipped message="infra (<class>): <detail>">
// and adjusting the suite counts. Best-effort: any error logs and leaves the
// original file untouched — the classification in state.json/report.md
// remains the authoritative verdict regardless.
func markInfraSkipped(jobDir string, res Result) {
	if !infraClasses[res.Classification] {
		return
	}
	path := filepath.Join(jobDir, "junit.xml")
	raw, err := os.ReadFile(path)
	if err != nil {
		return // no junit produced; nothing to rewrite
	}
	var suites junit.Testsuites
	if err := xml.Unmarshal(raw, &suites); err != nil {
		log.Printf("infra junit rewrite: parse %s: %v", path, err)
		return
	}
	msg := "infra (" + res.Classification + ")"
	if res.Detail != "" {
		// Keep the snippet short; the full detail lives in state.json.
		if len(res.Detail) > 200 {
			res.Detail = res.Detail[:200]
		}
		msg += ": " + res.Detail
	}
	totalFailures, totalErrors := 0, 0
	for si := range suites.Suites {
		suite := &suites.Suites[si]
		failures, errors := 0, 0
		for i := range suite.Testcases {
			tc := &suite.Testcases[i]
			switch {
			case tc.Failure != nil:
				tc.Skipped = &junit.Result{Message: msg, Type: tc.Failure.Type}
				tc.Failure = nil
				failures++
			case tc.Error != nil:
				tc.Skipped = &junit.Result{Message: msg, Type: tc.Error.Type}
				tc.Error = nil
				errors++
			}
		}
		suite.Failures -= failures
		suite.Errors -= errors
		suite.Skipped += failures + errors
		totalFailures += failures
		totalErrors += errors
	}
	if totalFailures+totalErrors == 0 {
		return
	}
	suites.Failures -= totalFailures
	suites.Errors -= totalErrors
	suites.Skipped += totalFailures + totalErrors
	out, err := xml.MarshalIndent(&suites, "", "\t")
	if err != nil {
		log.Printf("infra junit rewrite: marshal %s: %v", path, err)
		return
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o644); err != nil {
		log.Printf("infra junit rewrite: write %s: %v", path, err)
	}
}

// stageStartupScript copies the custom startup script into the mounted job
// dir so the manager can read it at /curpath/startup.sh. Re-copied on every
// Run, so requeued jobs after a resume always get the current script.
func stageStartupScript(path, jobDir string) error {
	src, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read custom startup script: %w", err)
	}
	if err := os.WriteFile(filepath.Join(jobDir, "startup.sh"), src, 0o755); err != nil {
		return fmt.Errorf("stage custom startup script: %w", err)
	}
	return nil
}

// prepareVMFile checks that a VM metadata source is a regular file (docker
// -v would create a missing source as a directory) and removes any copy of
// it left in the job dir by an older citrun, so a resumed or rerun run dir
// does not carry the credential into the next upload.
func prepareVMFile(src, jobDir, key string) error {
	info, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("VM metadata file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("VM metadata file %s: not a regular file", src)
	}
	if err := os.Remove(filepath.Join(jobDir, key)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove staged VM metadata file: %w", err)
	}
	return nil
}

// clearAttemptJUnit prevents a provisioning failure on a retry from reusing
// a previous attempt's successful result and kmod evidence.
func clearAttemptJUnit(jobDir string) error {
	err := os.Remove(filepath.Join(jobDir, "junit.xml"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (d *DockerExecutor) Run(ctx context.Context, job Job, zone, jobDir string) Result {
	if err := clearAttemptJUnit(jobDir); err != nil {
		return Result{ClassError, "clear previous JUnit: " + err.Error()}
	}
	logf, err := os.Create(filepath.Join(jobDir, "job.log"))
	if err != nil {
		return Result{ClassError, err.Error()}
	}
	defer logf.Close()

	if d.CustomStartupScript != "" {
		if err := stageStartupScript(d.CustomStartupScript, jobDir); err != nil {
			return Result{ClassError, err.Error()}
		}
	}

	// VM metadata files (credentials by design) are bind-mounted read-only by
	// buildDockerArgs; nothing is written to the job dir.
	for _, key := range imagetest.SortedVMMetadataKeys(d.VMMetadataFiles) {
		if err := prepareVMFile(d.VMMetadataFiles[key], jobDir, key); err != nil {
			return Result{ClassError, err.Error()}
		}
	}

	hard := time.Duration(job.Timeout) + hardTimeoutSlack
	cctx, cancel := context.WithTimeout(ctx, hard)
	defer cancel()

	cmd := exec.Command("docker", buildDockerArgs(d, job, zone, jobDir)...)
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		return Result{ClassError, "docker start: " + err.Error()}
	}
	waitErr := make(chan error, 1)
	go func() { waitErr <- cmd.Wait() }()

	var runErr error
	timedOut := false
	select {
	case runErr = <-waitErr:
	case <-cctx.Done():
		timedOut = cctx.Err() == context.DeadlineExceeded
		// CommandContext would only kill the docker CLI; kill the container.
		exec.Command("docker", "kill", containerName(d.RunID, job.ID)).Run()
		runErr = <-waitErr
	}
	res := classifyResult(runErr, jobDir, timedOut)
	markInfraSkipped(jobDir, res)
	return res
}

// Attach re-joins a container that survived an orchestrator crash: block
// until it exits, then classify its artifacts.
func (d *DockerExecutor) Attach(job Job, jobDir string) Result {
	exec.Command("docker", "wait", containerName(d.RunID, job.ID)).Run()
	res := classifyResult(nil, jobDir, false)
	markInfraSkipped(jobDir, res)
	return res
}

func (d *DockerExecutor) ContainerExists(jobID string) bool {
	out, err := exec.Command("docker", "ps", "-q", "--filter", "name=^"+containerName(d.RunID, jobID)+"$").Output()
	return err == nil && len(bytes.TrimSpace(out)) > 0
}
