// prifly is the Pri-Fly command-line interface: it opens one local authority,
// runs one command against it and reports one document on stdout.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
	"github.com/stenhigh/prifly/internal/release"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func main() {
	if handled, code := flow.SchemaWorker(os.Args[1:], os.Stdin, os.Stdout); handled {
		os.Exit(code)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(execute(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

type cli struct {
	project, format string
	out             io.Writer
	errout          io.Writer
	help, version   bool
	projectExplicit bool
}

var updateBinary = func(ctx context.Context, version string) (release.Result, error) {
	return release.DefaultUpdater(version).Update(ctx)
}

type usageError string

func (e usageError) Error() string { return string(e) }

// refusal is a refusal of the project surface whose code travels in the
// envelope rather than inside its own sentence. These used to be usageError
// values beginning "project_compile_unknown_host: ", which put every one of a
// hundred and three distinct refusals on the wire as code "invalid_usage" with
// the real code buried in prose a reader had to parse. refusal-check forbade
// exactly this for errors.New and fmt.Errorf and never looked at usageError,
// so the rule held everywhere except the surface with the most codes.
//
// Nothing a reader sees is lost: a refusal is always a JSON envelope on
// stderr, so `code` and `message` arrive together either way.
func refusal(code, detail string) error {
	return &prifly.Fault{Code: code, Message: detail}
}
func commandID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return "command:" + hex.EncodeToString(b[:])
}

func execute(ctx context.Context, args []string, out, errout io.Writer) int {
	c := cli{project: ".", format: "text", out: out, errout: errout}
	args, err := c.globals(args)
	if err == nil {
		err = c.run(ctx, args)
	}
	if err == nil {
		return 0
	}
	p, exit := makeProblem(err)
	enc := json.NewEncoder(errout)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(p)
	return exit
}
func makeProblem(err error) (prifly.Problem, int) {
	var cleanup *projectCleanupError
	if errors.As(err, &cleanup) {
		p, exit := makeProblem(cleanup.Cause)
		p.Message += "; " + cleanup.Detail
		p.SafeNextActions = cleanup.Actions
		return p, exit
	}
	var input usageError
	if errors.As(err, &input) {
		return prifly.ProblemFor(&flow.Problem{Code: "invalid_usage", Message: string(input)})
	}
	return prifly.ProblemFor(err)
}

func (c *cli) globals(args []string) ([]string, error) {
	rest := []string{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--help" || a == "-h":
			// Reading the form of a command opens no authority, so this is
			// answered before --project is even required.
			c.help = true
		case a == "--json":
			c.format = "json"
		case a == "--project":
			if i+1 == len(args) {
				return nil, usageError("--project needs a directory")
			}
			i++
			c.project = args[i]
			c.projectExplicit = true
		case strings.HasPrefix(a, "--project="):
			c.project = strings.TrimPrefix(a, "--project=")
			c.projectExplicit = true
		case a == "--format":
			if i+1 == len(args) {
				return nil, usageError("--format needs text, json or csv")
			}
			i++
			c.format = args[i]
		case strings.HasPrefix(a, "--format="):
			c.format = strings.TrimPrefix(a, "--format=")
		default:
			rest = append(rest, a)
		}
	}
	// --version is only the version request when it is the whole invocation:
	// ref and package verify take a --version of their own, and swallowing it
	// here would silently drop their argument.
	if len(rest) == 1 && rest[0] == "--version" {
		c.version, rest = true, nil
	}
	if c.help || c.version {
		return rest, nil
	}
	if c.project == "" {
		return nil, usageError("--project needs a directory; received " + strconv.Quote(c.project))
	}
	if c.format != "text" && c.format != "json" && c.format != "csv" {
		return nil, usageError("--format is text, json or csv; received " + strconv.Quote(c.format))
	}
	return rest, nil
}
func flags(name string) *flag.FlagSet {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	return f
}
func parse(f *flag.FlagSet, args []string) error {
	if err := f.Parse(args); err != nil {
		return usageError(f.Name() + ": " + err.Error() + acceptedForm(f.Name()))
	}
	if f.NArg() != 0 {
		return usageError(f.Name() + " received unexpected arguments " + strconv.Quote(strings.Join(f.Args(), " ")) + acceptedForm(f.Name()))
	}
	return nil
}
func (c *cli) emit(value any) error {
	if c.format == "csv" {
		return writeCSV(c.out, value)
	}
	if c.format == "text" {
		if view, ok := value.(prifly.RunView); ok {
			return renderRun(c.out, view)
		}
	}
	enc := json.NewEncoder(c.out)
	enc.SetEscapeHTML(true)
	if c.format == "text" {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(value)
}

// helpEntries splits the help text into its command entries. The full text is
// the only source of usage: a second per-command text would drift from it after
// the first flag change.
func helpEntries() [][]string {
	entries := [][]string{}
	for _, line := range strings.Split(help, "\n") {
		switch {
		case strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") && strings.TrimSpace(line) != "":
			entries = append(entries, []string{line})
		case strings.HasPrefix(line, "   ") && len(entries) != 0 && strings.TrimSpace(line) != "":
			entries[len(entries)-1] = append(entries[len(entries)-1], line)
		default:
			entries = append(entries, nil)
		}
	}
	return entries
}

// helpMatches reports whether one entry documents the asked-for command. An
// entry may state several whole forms separated by ` | ` (`capacity show |
// capacity set ...`), and any one of them documents the command; a refusal that
// could not read the form of `capacity set` had none to show.
func helpMatches(entry []string, topic []string) bool {
	command, _, _ := strings.Cut(strings.TrimSpace(entry[0]), "  ")
	for _, form := range strings.Split(command, " | ") {
		if helpFormMatches(strings.Fields(form), topic) {
			return true
		}
	}
	return false
}

// helpFormMatches matches one form. A token may list alternatives
// (`status|next|explain`), so each asked word is matched against the
// alternatives of the token in its position.
func helpFormMatches(tokens []string, topic []string) bool {
	if len(tokens) < len(topic) {
		return false
	}
	for i, word := range topic {
		if !slices.Contains(strings.Split(tokens[i], "|"), word) {
			return false
		}
	}
	return true
}

// helpTopic returns the usage of the commands a topic names, or an empty string
// when the topic names none.
func helpTopic(topic []string) string {
	lines := []string{}
	for _, entry := range helpEntries() {
		if len(entry) != 0 && helpMatches(entry, topic) {
			lines = append(lines, entry...)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// acceptedForm states the usage a refusal should have been given, read from the
// same help text `prifly help` prints, so the two can never disagree about the
// form. A flag set whose name documents no command adds nothing rather than a
// guess: "unexpected arguments" with no form at all is what this replaces.
func acceptedForm(name string) string {
	entry := helpTopic(strings.Fields(name))
	if entry == "" {
		return ""
	}
	// Only the first line of an entry carries the form; the rest of it explains
	// the command, and an entry that ends its form at the newline would take the
	// indentation of the explanation with it.
	line, _, _ := strings.Cut(strings.TrimSpace(entry), "\n")
	form, _, _ := strings.Cut(line, "  ")
	return "; the accepted form is " + strings.TrimSpace(form)
}

// operationError names both what was asked for and what the group accepts, and
// reads one list per group, so an operation added to a switch cannot go on
// missing from the refusal: `claim create-set` and `claim heartbeat` shipped
// while the fall-through still offered three of the five.
// operationForms reads the operations a group accepts from the same help text
// `prifly help GROUP` prints, so a refusal cannot offer a set the documentation
// does not: the claim fall-through offered three of the five for two releases,
// omitting create-set and heartbeat, which the group's own first line listed.
func operationForms(group string) []string {
	operations := []string{}
	for _, line := range strings.Split(helpTopic([]string{group}), "\n") {
		// Only the first line of an entry states forms; the explanation under it
		// is indented further and must not be read as one.
		if !strings.HasPrefix(line, "  "+group+" ") {
			continue
		}
		form, _, _ := strings.Cut(strings.TrimSpace(line), "  ")
		for _, alternative := range strings.Split(form, " | ") {
			fields := strings.Fields(alternative)
			if len(fields) < 2 || fields[0] != group || strings.HasPrefix(fields[1], "-") {
				continue
			}
			for _, name := range strings.Split(fields[1], "|") {
				if !slices.Contains(operations, name) {
					operations = append(operations, name)
				}
			}
		}
	}
	return operations
}

// operationError names both what was asked for and what the group accepts. A
// mistyped operation used to be answered with a flag it never mentioned, or
// with a list that had stopped matching the switch below it.
func operationError(group string, args []string) error {
	forms := strings.Join(operationForms(group), "|")
	if len(args) == 0 {
		return usageError(group + " requires " + forms)
	}
	article := "a "
	if strings.ContainsRune("aeiou", rune(group[0])) {
		article = "an "
	}
	return usageError(strconv.Quote(args[0]) + " is not " + article + group + " operation; " + group + " requires " + forms)
}

func (c *cli) versionView() map[string]any {
	return map[string]any{"schema_version": "foundation-version/1", "version": prifly.Version, "semantics_profile": flow.Profile, "go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH}
}

// mutatingCommands names every command that may write to an authority, as the
// subcommands it is reached by. It is a table because it is a list of facts: as
// a chain of string comparisons it was read as logic, and a command added to
// one place but not the other opened the authority in the wrong mode.
var mutatingCommands = map[string][]string{
	"run":     {"start", "fork", "drive", "pause", "cancel", "stop", "release", "resume", "reopen", "waive", "resolve"},
	"control": {"stop", "release"},
	"package": {"import", "remove", "quarantine", "revoke", "restore", "trust-root"},
	// create-set writes a set of claims in one transaction and was absent
	// here for two releases: it was in the switch, in the help and in the
	// refusal, so it looked implemented and answered read_only to everyone
	// who called it.
	"claim":    {"create", "create-set", "release", "heartbeat"},
	"session":  {"attach", "publish", "action", "submit", "take", "disconnect"},
	"action":   {"propose", "admit"},
	"capacity": {"set"},
	"artifact": {"import", "export"},
	"source":   {"import"},
	"task":     {"prepare"},
}

// readingCommands are groups where everything writes except the named reads.
var readingCommands = map[string][]string{
	"approval": {"list"},
	"grant":    {"list"},
}

// mutates reports whether a command needs an authority opened for writing.
func mutates(args []string) bool {
	if len(args) >= 3 && args[0] == "package" && args[1] == "schema-migration" {
		return args[2] == "apply"
	}
	if len(args) >= 3 && args[0] == "storage" {
		return args[1] == "budget" && args[2] == "set" && !slices.Contains(args[3:], "--prepare")
	}
	if len(args) < 2 {
		return false
	}
	if slices.Contains(mutatingCommands[args[0]], args[1]) {
		return true
	}
	if reads, ok := readingCommands[args[0]]; ok {
		return !slices.Contains(reads, args[1])
	}
	// A decision is answered under the run it belongs to: `run decision <id>
	// request|answer` writes, and every other decision subcommand reads.
	return args[0] == "run" && args[1] == "decision" && len(args) > 3 && (args[3] == "request" || args[3] == "answer")
}

// showHelp answers a help request without opening an authority: reading the
// form of a command is not an operation on a project.
func (c *cli) showHelp(topic []string) error {
	text := help
	if len(topic) != 0 {
		if text = helpTopic(topic); text == "" {
			return usageError("no command matches " + strconv.Quote(strings.Join(topic, " ")) + "; run prifly help for the full list")
		}
	}
	_, err := io.WriteString(c.out, text)
	return err
}

// contractNames lists every contract name the schema command answers for.
func contractNames() ([]string, error) {
	names, err := prifly.PublicSchemaNames()
	if err != nil {
		return nil, err
	}
	baseline, err := flow.ProtocolSchemaNames()
	if err != nil {
		return nil, err
	}
	// Authoring documents are what a project author writes; wire contracts are
	// what the engine exchanges. Both are read with the same command because an
	// author looking for a form has no way to know which kind theirs is.
	authoring, err := prifly.AuthoringSchemaNames()
	if err != nil {
		return nil, err
	}
	names = append(names, baseline...)
	names = append(names, authoring...)
	slices.Sort(names)
	return slices.Compact(names), nil
}

// emitContractDefinition answers for one definition inside a bundle. Reading a
// single form otherwise costs the whole bundle, which for the assisted session
// contracts is hundreds of kilobytes of context spent on one field.
func (c *cli) emitContractDefinition(name, definition string) error {
	body, err := contractSchema(name)
	if err != nil {
		return err
	}
	var bundle map[string]json.RawMessage
	if err := json.Unmarshal(body, &bundle); err != nil {
		return err
	}
	var defs map[string]json.RawMessage
	if raw, ok := bundle["$defs"]; ok {
		if err := json.Unmarshal(raw, &defs); err != nil {
			return err
		}
	}
	if _, exists := defs[definition]; !exists {
		return &flow.Problem{Code: "unsupported_contract", Path: "/$defs/" + definition, Message: name + " declares no definition named " + definition}
	}
	// A definition without the definitions it references is unreadable, so the
	// answer carries its closure and nothing else.
	selected := map[string]json.RawMessage{}
	var visit func(string) error
	visit = func(current string) error {
		if _, seen := selected[current]; seen {
			return nil
		}
		raw, exists := defs[current]
		if !exists {
			return &flow.Problem{Code: "unsupported_contract", Path: "/$defs/" + current, Message: name + " references a definition it does not declare: " + current}
		}
		selected[current] = raw
		for _, match := range contractReference.FindAllStringSubmatch(string(raw), -1) {
			if err := visit(match[1]); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(definition); err != nil {
		return err
	}
	answer := map[string]any{"$schema": "https://json-schema.org/draft/2020-12/schema", "$ref": "#/$defs/" + definition, "$defs": selected}
	if title, ok := bundle["title"]; ok {
		answer["title"] = title
	}
	return c.emit(answer)
}

var contractReference = regexp.MustCompile(`"\$ref"\s*:\s*"#/\$defs/([^"]+)"`)

// contractNameForReference converts the declared reference form a handed task
// uses (`core:schema/step-result`) into the contract name (`StepResult`). A
// caller reading its own task should not have to know the two differ.
func contractNameForReference(reference string) string {
	_, tail, found := strings.Cut(reference, "/")
	if !found {
		return ""
	}
	name := ""
	for _, word := range strings.Split(tail, "-") {
		if word == "" {
			return ""
		}
		name += strings.ToUpper(word[:1]) + word[1:]
	}
	return name
}

func contractSchema(name string) ([]byte, error) {
	b, err := prifly.PublicSchema(name)
	if err == nil {
		return b, nil
	}
	if b, baselineErr := flow.ProtocolSchema(name); baselineErr == nil {
		return b, nil
	}
	if b, authoringErr := prifly.AuthoringSchema(name); authoringErr == nil {
		return b, nil
	}
	if alias := contractNameForReference(name); alias != "" {
		if b, aliasErr := prifly.PublicSchema(alias); aliasErr == nil {
			return b, nil
		}
		if b, aliasErr := flow.ProtocolSchema(alias); aliasErr == nil {
			return b, nil
		}
	}
	// A name this binary does not carry may still be declared by a package the
	// authority installed, and that is a different command. The pointer used to
	// depend on the name being written in full, which is exactly what a reader
	// does not know yet: the executor of an assisted step, refused by a package
	// schema, went looking through the authority's files for it.
	pointer := "; a schema declared by an installed package is read with package inspect --component ID, using the id the package declares"
	if strings.Contains(name, ":") {
		pointer = "; a schema declared by an installed package is read with package inspect --component " + name
	}
	return nil, &flow.Problem{Code: "unsupported_contract", Message: "no built-in contract is named " + name + pointer}
}

// outsideAuthority reports whether a named file cannot be inside the selected
// authority at all, which is a question about the argument, not about anything
// the file contains.
func outsideAuthority(path string) bool {
	if filepath.IsAbs(path) {
		return true
	}
	return slices.Contains(strings.Split(filepath.ToSlash(filepath.Clean(path)), "/"), "..")
}

func (c *cli) run(ctx context.Context, args []string) error {
	if c.version {
		// `tool --version` is expected to answer in one line. The `version`
		// command still reports the build environment the same way every other
		// command reports its view.
		if c.format == "text" {
			_, err := fmt.Fprintln(c.out, "prifly "+prifly.Version)
			return err
		}
		return c.emit(c.versionView())
	}
	// exit-codes is a topic, not an operation on a project, but it is listed
	// among the commands and a reader types what the list shows. Both spellings
	// reach the same entry.
	if c.help || len(args) == 0 || args[0] == "help" || args[0] == "exit-codes" {
		topic := args
		if len(topic) != 0 && topic[0] == "help" {
			topic = topic[1:]
		}
		return c.showHelp(topic)
	}
	switch args[0] {
	case "update":
		if len(args) != 1 {
			return usageError("update takes no arguments")
		}
		result, err := updateBinary(ctx, prifly.Version)
		if err != nil {
			return err
		}
		return c.emit(result)
	case "version":
		if len(args) != 1 {
			return usageError("version takes no arguments")
		}
		return c.emit(c.versionView())
	case "monitor":
		return c.monitor(ctx, c.project, args[1:])
	case "reset":
		return c.resetLocalInstallation(ctx, args[1:])
	case "init":
		f := flags("init")
		profile := f.String("profile", flow.Profile, "explicit execution semantics profile")
		if err := f.Parse(args[1:]); err != nil {
			return usageError("init: " + err.Error() + acceptedForm("init"))
		}
		if f.NArg() > 1 {
			return usageError("init takes at most one directory")
		}
		root := c.project
		if f.NArg() == 1 {
			root = f.Arg(0)
		}
		registration, err := lockAuthorityRegistration()
		if err != nil {
			return err
		}
		defer registration.Close()
		if err := prifly.InitProfile(root, *profile); err != nil {
			return err
		}
		absolute, err := filepath.Abs(root)
		if err != nil {
			return err
		}
		if err := registerMonitorRoot(absolute); err != nil {
			return err
		}
		return c.emit(map[string]any{"schema_version": "foundation-init/1", "project": absolute, "initialized": true, "installed_packages": 0, "network_used": false})
	case "capabilities":
		if len(args) != 1 {
			return usageError("capabilities takes no arguments")
		}
		return c.emit(prifly.Capabilities())
	case "ref":
		return c.ref(args[1:])
	case "schema":
		if len(args) == 3 && args[1] != "" && strings.HasPrefix(args[2], "--def=") {
			return c.emitContractDefinition(args[1], strings.TrimPrefix(args[2], "--def="))
		}
		if len(args) == 4 && args[2] == "--def" {
			return c.emitContractDefinition(args[1], args[3])
		}
		if len(args) == 1 {
			names, err := contractNames()
			if err != nil {
				return err
			}
			return c.emit(map[string]any{"schema_version": "foundation-contract-index/1", "contracts": names})
		}
		if len(args) != 2 {
			return usageError("schema takes one contract name, or none to list them")
		}
		b, err := contractSchema(args[1])
		if err != nil {
			return err
		}
		return c.emit(json.RawMessage(b))
	case "step":
		return c.step(ctx, args[1:])
	case "project":
		return c.projectCommand(ctx, args[1:])
	case "storage":
		return c.storage(ctx, args[1:])
	}
	readOnly := !mutates(args)
	e, err := c.openWithMonitor(c.project, readOnly)
	if err != nil {
		return err
	}
	defer e.Close()
	switch args[0] {
	case "doctor":
		if len(args) == 2 && args[1] == "--storage" {
			view, err := e.StorageBudgetStatus(ctx)
			if emitErr := c.emit(view); emitErr != nil {
				return emitErr
			}
			return err
		}
		if len(args) == 3 && args[1] == "--claim" && args[2] != "" {
			view, diagnosisErr := e.DiagnoseClaim(ctx, args[2])
			if err := c.emit(view); err != nil {
				return err
			}
			return diagnosisErr
		}
		if len(args) != 1 {
			return usageError("doctor [--claim ID | --storage]")
		}
		result, err := e.Check(ctx)
		if err != nil {
			return err
		}
		return c.emit(result)
	case "inventory":
		if len(args) != 1 {
			return usageError("inventory takes no arguments")
		}
		defs, _, err := e.Inventory()
		if err != nil {
			return err
		}
		return c.emit(map[string]any{"schema_version": "foundation-inventory/1", "definitions": defs})
	case "validate", "preview":
		f := flags(args[0])
		path := f.String("workflow", "", "explicit workflow file")
		brief := f.String("brief", "", "optional explicit brief to preview")
		refFiles := bindings{}
		f.Var(refFiles, "input-ref", "explicit immutable input port=REF.json")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *path == "" {
			return usageError("--workflow is required")
		}
		var refs map[string]prifly.ArtifactRef
		if len(refFiles) > 0 {
			refs = map[string]prifly.ArtifactRef{}
			for port, file := range refFiles {
				var ref prifly.ArtifactRef
				if err := readJSON(c.requestFile(file), &ref); err != nil {
					return err
				}
				refs[port] = ref
			}
		}
		// This command reads a compiled graph inside the authority. An author
		// pointing it at a workflow folder elsewhere is asking a different
		// question, and one command answers it without creating a Run. Only the
		// named path is judged here: an unsafe path found inside a document is
		// a different refusal and keeps its own code.
		if outsideAuthority(*path) {
			// The old hint sent the reader to project compile --output DIR,
			// which refuses to write inside an authority, while this command
			// refuses to read outside one: the two requirements never meet, so
			// the advice was a dead end nobody could leave except by trial.
			return refusal("unsafe_path", args[0]+" reads a workflow inside the selected authority, and --workflow is resolved from the authority root, not the working directory; absolute paths, traversal and symlinks are refused. Seal an authoring folder with project compile --repository DIR --package NAME --host HOST --output DIR, then copy the sealed workflow into the authority to read it here")
		}
		// The shared not_found says "run, definition, artifact or file", which
		// lists what the subject might have been instead of naming it. Here the
		// root the path was resolved from is the whole answer: a file that
		// plainly exists beside the caller is absent from the authority.
		if _, statErr := os.Stat(filepath.Join(c.project, filepath.FromSlash(*path))); errors.Is(statErr, os.ErrNotExist) {
			return &prifly.Fault{Code: "not_found", Message: "no file at " + *path + " under the authority at " + c.project + "; --workflow is resolved from the authority root, not the working directory"}
		}
		result, err := e.Preview(prifly.PreviewOptions{WorkflowFile: *path, BriefFile: *brief, InputRefs: refs})
		if err != nil {
			return err
		}
		return c.emit(result)
	case "run":
		return c.runCommand(ctx, e, args[1:])
	case "control":
		return c.control(ctx, e, args[1:])
	case "package":
		return c.packages(ctx, e, args[1:])
	case "claim":
		return c.claims(ctx, e, args[1:])
	case "session":
		return c.session(ctx, e, args[1:])
	case "action":
		return c.action(ctx, e, args[1:])
	case "approval":
		return c.approval(ctx, e, args[1:])
	case "grant":
		return c.grant(ctx, e, args[1:])
	case "capacity":
		return c.capacity(ctx, e, args[1:])
	case "artifact":
		return c.artifact(ctx, e, args[1:])
	case "source":
		return c.source(e, args[1:])
	case "task":
		return c.task(e, args[1:])
	case "telemetry":
		return c.telemetry(ctx, e, args[1:])
	case "command":
		if len(args) < 2 || args[1] != "receipt" {
			return usageError("command receipt --id COMMAND_ID")
		}
		f := flags("command receipt")
		id := f.String("id", "", "")
		if err := parse(f, args[2:]); err != nil {
			return err
		}
		if *id == "" {
			return usageError("command receipt requires --id")
		}
		receipt, err := e.Receipt(ctx, *id)
		if err != nil {
			return err
		}
		return c.emit(map[string]any{"schema_version": "foundation-receipt/1", "receipt": receipt})
	default:
		return usageError(strconv.Quote(args[0]) + " is not a Pri-Fly command; run prifly help for the command set")
	}
}

// action exposes the two durable parts of a managed operation. Both commands
// stop before delivery, so no adapter or external target is contacted here.
func (c *cli) action(ctx context.Context, e *prifly.Engine, args []string) error {
	// The operation is checked before the flags: a mistyped one was answered
	// with "requires --file COMMAND.json", a flag the reader never asked about.
	if len(args) == 0 || !slices.Contains(operationForms("action"), args[0]) {
		return operationError("action", args)
	}
	f := flags("action " + args[0])
	file := f.String("file", "", "")
	if err := parse(f, args[1:]); err != nil {
		return err
	}
	if *file == "" {
		return usageError("action " + args[0] + " requires --file COMMAND.json")
	}
	data, err := readFile(*file, prifly.MaxDefinitionBytes)
	if err != nil {
		return err
	}
	switch args[0] {
	case "propose":
		command, err := prifly.ParseProposeActionCommand(data)
		if err != nil {
			return usageError("Invalid closed action proposal")
		}
		result, err := e.ProposeSessionAction(ctx, command)
		if err != nil {
			return err
		}
		return c.commandResult(result)
	case "admit":
		command, err := prifly.ParseAdmitActionCommand(data)
		if err != nil {
			return usageError("Invalid closed action admission")
		}
		result, err := e.AdmitSessionAction(ctx, command)
		if err != nil {
			return err
		}
		return c.commandResult(result)
	default:
		return operationError("action", args)
	}
}

type bindings map[string]string

func (b bindings) String() string { return "port=path" }
func (b bindings) Set(s string) error {
	port, path, ok := strings.Cut(s, "=")
	if !ok || port == "" || path == "" {
		return errors.New("expected port=path")
	}
	if _, exists := b[port]; exists {
		return errors.New("duplicate input")
	}
	b[port] = path
	return nil
}
func (c *cli) runCommand(ctx context.Context, e *prifly.Engine, args []string) error {
	if len(args) == 0 || !slices.Contains(operationForms("run"), args[0]) {
		// Before the Run ID is demanded: `run bogus` was answered with the
		// missing ID of an operation that does not exist.
		return operationError("run", args)
	}
	if args[0] == "list" {
		return c.runList(ctx, e, args[1:])
	}
	if args[0] == "start" {
		f := flags("run start")
		workflow := f.String("workflow", "", "")
		brief := f.String("brief", "", "")
		id := f.String("command-id", "", "")
		drive := f.Bool("drive", false, "")
		schemaMigration := f.String("schema-migration", "", "explicit recorded schema migration decision for this new Run")
		grant := f.String("grant", "", "control grant that authorises a brief recording confirmation as standing_grant; starting spends one of its operations")
		inputs := bindings{}
		f.Var(inputs, "input", "")
		refFiles := bindings{}
		f.Var(refFiles, "input-ref", "")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *workflow == "" || *brief == "" {
			return usageError("run start requires --workflow FILE and --brief FILE")
		}
		if *id == "" {
			*id = commandID()
		}
		refs := map[string]prifly.ArtifactRef{}
		for port, path := range refFiles {
			var ref prifly.ArtifactRef
			if err := readJSON(c.requestFile(path), &ref); err != nil {
				return err
			}
			refs[port] = ref
		}
		result, err := e.Start(ctx, prifly.StartOptions{ChatURL: hostRunChatURL(""), CommandID: *id, WorkflowFile: *workflow, BriefFile: *brief, Inputs: inputs, InputRefs: refs, GrantID: *grant, SchemaMigrationID: *schemaMigration})
		if err != nil {
			return err
		}
		if !*drive {
			return c.commandResult(result)
		}
		if err := e.Drive(ctx, result.Receipt.RunID); err != nil {
			return err
		}
		view, err := e.View(ctx, result.Receipt.RunID)
		if err != nil {
			return err
		}
		return c.emit(view)
	}
	if args[0] == "fork" {
		f := flags("run fork")
		file := f.String("file", "", "")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *file == "" {
			return usageError("run fork requires --file FILE")
		}
		var command prifly.ForkCommand
		if err := readJSON(c.requestFile(*file), &command); err != nil {
			return err
		}
		result, err := e.Fork(ctx, command)
		if err != nil {
			return err
		}
		return c.commandResult(result)
	}
	if len(args) < 2 || strings.HasPrefix(args[1], "-") {
		return usageError("An explicit run ID is required immediately after the run operation")
	}
	id := args[1]
	f := flags("run " + args[0])
	command := f.String("command-id", "", "")
	reason := f.String("reason", "", "")
	switch args[0] {
	case "decisions":
		if err := parse(f, args[2:]); err != nil {
			return err
		}
		view, err := e.View(ctx, id)
		if err != nil {
			return err
		}
		ledger := map[string]any{"schema_version": "run-decision-ledger/1", "run_id": id, "run_version": view.RunVersion, "package_profile": decisionProfile(view.Run.DecisionSheet), "records": view.Run.DecisionLedger, "pending": view.Run.PendingDecision}
		// The answer names the digest of the exact request it answers, and this
		// is the read that has to supply it: it is derived, so it appears in no
		// stored field, and every command receipt carries an unrelated digest of
		// its own payload under the same word.
		if view.Run.PendingDecision != nil {
			digest, err := prifly.DecisionRequestDigest(*view.Run.PendingDecision)
			if err != nil {
				return err
			}
			ledger["pending_request_digest"] = digest
		}
		return c.emit(ledger)
	case "decision":
		if len(args) < 3 {
			return usageError("run decision RUN_ID request --attempt ID --envelope-digest DIGEST --decision ID --expected-run-version N | answer --decision ID --request-digest DIGEST --expected-run-version N --value JSON")
		}
		switch args[2] {
		case "request":
			attemptID := f.String("attempt", "", "current session attempt ID")
			envelopeDigest := f.String("envelope-digest", "", "current session envelope digest")
			decisionID := f.String("decision", "", "declared runtime decision ID")
			expectedVersion := f.Int64("expected-run-version", -1, "current Run version from session task")
			yieldExecution := f.Bool("yield-execution", false, "for assisted-session/6: transfer control and stop using this delivery after an accepted request")
			if err := parse(f, args[3:]); err != nil {
				return err
			}
			if *attemptID == "" || *envelopeDigest == "" || *decisionID == "" || *expectedVersion < 0 {
				return usageError("run decision RUN_ID request requires --attempt ID --envelope-digest DIGEST --decision ID --expected-run-version N")
			}
			view, err := e.View(ctx, id)
			if err != nil {
				return err
			}
			definitionDigest := "sha256:undeclared"
			if view.Run.DecisionCatalog != nil {
				for _, definition := range view.Run.DecisionCatalog.Decisions {
					if definition.ID != *decisionID {
						continue
					}
					definitionDigest, err = prifly.DecisionDefinitionDigest(definition)
					if err != nil {
						return err
					}
					break
				}
			}
			version := prifly.DecisionRequestVersion
			if *yieldExecution {
				version = prifly.DecisionRequestTimingVersion
			}
			result, err := e.RequestDecision(ctx, prifly.DecisionRequest{SchemaVersion: version, RunID: id, AttemptID: *attemptID, EnvelopeDigest: *envelopeDigest, DecisionID: *decisionID, DefinitionDigest: definitionDigest, ExpectedRunVersion: *expectedVersion, YieldExecution: *yieldExecution})
			if err != nil {
				return err
			}
			return c.commandResult(result)
		case "answer":
			decisionID := f.String("decision", "", "pending decision ID")
			requestDigest := f.String("request-digest", "", "pending_request_digest from run decisions")
			expectedVersion := f.Int64("expected-run-version", -1, "current Run version from run decisions")
			value := f.String("value", "", "typed JSON answer for the pending decision")
			if err := parse(f, args[3:]); err != nil {
				return err
			}
			if *decisionID == "" || *requestDigest == "" || *expectedVersion < 0 || *value == "" {
				return usageError("run decision RUN_ID answer requires --decision ID --request-digest DIGEST --expected-run-version N --value JSON")
			}
			view, err := e.View(ctx, id)
			if err != nil {
				return err
			}
			answer, err := flow.Canonical([]byte(*value))
			if err != nil {
				return usageError("run decision answer --value must be JSON")
			}
			request := view.Run.PendingDecision
			if request == nil {
				return usageError("this Run awaits no decision; run decisions reports what it holds")
			}
			if request.DecisionID != *decisionID {
				return usageError("the pending decision is " + strconv.Quote(request.DecisionID) + "; received " + strconv.Quote(*decisionID))
			}
			if view.RunVersion != *expectedVersion {
				return usageError("the current Run version is " + strconv.FormatInt(view.RunVersion, 10) + "; received " + strconv.FormatInt(*expectedVersion, 10))
			}
			digest, err := prifly.DecisionRequestDigest(*request)
			if err != nil {
				return err
			}
			if digest != *requestDigest {
				return usageError("the pending request digest is " + digest + ", which run decisions reports as pending_request_digest; received " + strconv.Quote(*requestDigest))
			}
			result, err := e.AnswerDecision(ctx, prifly.DecisionAnswer{SchemaVersion: prifly.DecisionAnswerVersion, RunID: id, DecisionID: *decisionID, DefinitionDigest: request.DefinitionDigest, RequestDigest: *requestDigest, ExpectedRunVersion: *expectedVersion, Value: answer})
			if err != nil {
				return err
			}
			return c.commandResult(result)
		default:
			return usageError("run decision RUN_ID request --attempt ID --envelope-digest DIGEST --decision ID --expected-run-version N | answer --decision ID --request-digest DIGEST --expected-run-version N --value JSON")
		}
	case "status", "timing", "next", "explain", "drive":
		// drive answers with the shared read document, which status and timing
		// also return, so it says what the Run is and not what to do now. A
		// dependent session called `session task` after every successful step to
		// learn that -- nine extra round trips in one Run. Widening the read
		// contract for three commands to save a call in one is the wrong trade;
		// asking for the other document by name is not.
		driveNext := f.Bool("next", false, "with drive: answer with the next action instead of the run view")
		stopBeforeProgram := f.Bool("stop-before-program", false, "with drive: drive through control stages and handoffs, hand control back before a program step is admitted")
		if err := parse(f, args[2:]); err != nil {
			return err
		}
		if args[0] == "drive" {
			options := []prifly.DriveOption{}
			if *stopBeforeProgram {
				options = append(options, prifly.StopBeforeProgram())
			}
			if err := e.Drive(ctx, id, options...); err != nil {
				return err
			}
		} else if *stopBeforeProgram {
			return usageError("--stop-before-program is a bound on run drive; run status, next and explain execute nothing")
		}
		if args[0] == "next" || args[0] == "explain" || args[0] == "drive" && *driveNext {
			result, err := e.Next(ctx, id)
			if err != nil {
				return err
			}
			return c.emit(result)
		}
		view, err := e.View(ctx, id)
		if err != nil {
			return err
		}
		// A managed install can be replaced between two steps of a Run that
		// takes hours, and nothing said so: core_build is written when the Run
		// is created and never compared. The change is allowed — a Run executes
		// the semantics of its own recorded state version, not of the binary —
		// but it was invisible, and this is where a driver already looks. On
		// stderr, so a JSON reader's result is untouched.
		if note := coreBuildNote(view.Run.CoreBuild); note != "" {
			fmt.Fprintln(c.errout, note)
		}
		if args[0] == "timing" {
			if c.format == "text" {
				return renderTiming(c.out, view.Timing, view.Cut)
			}
			version := "foundation-timing-view/1"
			if view.Run.Profile == flow.CoreProfile {
				version = "core-timing-view/1"
			}
			return c.emit(map[string]any{"schema_version": version, "cut": view.Cut, "run_version": view.RunVersion, "timing": view.Timing})
		}
		return c.emit(view)
	case "progress":
		// What the Run's programs said about themselves over fd 4. It is read
		// beside the Run, never from it: reporting moves no Run version.
		if err := parse(f, args[2:]); err != nil {
			return err
		}
		view, err := e.ProgramProgress(ctx, id)
		if err != nil {
			return err
		}
		if c.format == "text" {
			return renderProgramProgress(c.out, view)
		}
		return c.emit(view)
	case "output":
		// What a program opened of its output: the newest bytes of each stream,
		// kept beside the Run. A program that did not open it answers with none.
		attempt := f.String("attempt", "", "the program attempt whose output to read")
		if err := parse(f, args[2:]); err != nil {
			return err
		}
		if *attempt == "" {
			return usageError("run output RUN_ID --attempt ATTEMPT_ID; run progress RUN_ID lists the program attempts")
		}
		view, err := e.ProgramOutput(ctx, id, *attempt)
		if err != nil {
			return err
		}
		if c.format == "text" {
			return renderProgramOutput(c.out, view)
		}
		return c.emit(view)
	case "events":
		// Both flags existed from the start and carried no description, so
		// neither appeared in any help: a reader who saw more:true had no way
		// to learn how to continue, and one went to the SQLite file instead --
		// which is the one thing an authority exists to make unnecessary.
		after := f.Int64("after", 0, "read events after this seq; the answer names the next value when it is partial")
		limit := f.Int("limit", 100, "how many events to read at most, 1..1000")
		if err := parse(f, args[2:]); err != nil {
			return err
		}
		view, err := e.Events(ctx, id, *after, *limit)
		if err != nil {
			return err
		}
		answer := map[string]any{"schema_version": "foundation-events/1", "view": view}
		// A partial answer says how to ask for the rest. Reporting only that
		// more exists leaves the reader to guess the form of the continuation.
		next := int64(0)
		if view.More && len(view.Events) != 0 {
			next = view.Events[len(view.Events)-1].Seq
			answer["next_after"] = next
		}
		// The text form was the JSON indented: a reader who asked for events
		// got the envelope first and had to know they sit under view.events.
		// One line per event, and the continuation spelled out.
		if c.format == "text" {
			for _, event := range view.Events {
				if _, err := fmt.Fprintf(c.out, "%d %s actor=%s command=%s\n", event.Seq, event.Type, event.Actor, event.CommandID); err != nil {
					return err
				}
			}
			if next != 0 {
				_, err := fmt.Fprintf(c.out, "more: run events %s --after %d\n", id, next)
				return err
			}
			return nil
		}
		return c.emit(answer)
	case "pause", "cancel", "stop":
		kind := f.String("kind", "pause", "")
		invocation := f.String("invocation", "", "restrict this invocation and its descendants within the selected Run")
		if err := parse(f, args[2:]); err != nil {
			return err
		}
		if *reason == "" {
			return usageError("--reason is required for a restriction")
		}
		if args[0] != "stop" {
			*kind = args[0]
		}
		if *command == "" {
			*command = commandID()
		}
		scope, scopeID := "run", id
		if *invocation != "" {
			view, err := e.View(ctx, id)
			if err != nil {
				return err
			}
			if view.Run.Invocations[*invocation] == nil {
				return usageError("--invocation must belong to the explicitly selected Run")
			}
			scope, scopeID = "invocation", *invocation
		}
		result, err := e.Restrict(ctx, prifly.RestrictCommand{SchemaVersion: "1", CommandID: *command, Scope: scope, ScopeID: scopeID, Kind: *kind, Reason: *reason})
		if err != nil {
			return err
		}
		return c.commandResult(result)
	case "release":
		epoch := f.Int64("expected-epoch", -1, "")
		stops := stringsFlag{}
		f.Var(&stops, "stop", "")
		if err := parse(f, args[2:]); err != nil {
			return err
		}
		if *epoch < 0 || len(stops) == 0 || *reason == "" {
			return usageError("release requires --expected-epoch N --stop ID:GENERATION --reason TEXT; it does not resume")
		}
		refs := []prifly.StopGeneration{}
		for _, s := range stops {
			idx := strings.LastIndex(s, ":")
			if idx < 1 {
				return usageError("--stop must contain ID:GENERATION")
			}
			generation, err := strconv.ParseInt(s[idx+1:], 10, 64)
			if err != nil || generation < 1 {
				return usageError("invalid stop generation")
			}
			refs = append(refs, prifly.StopGeneration{ID: s[:idx], Generation: generation})
		}
		if *command == "" {
			*command = commandID()
		}
		result, err := e.Release(ctx, prifly.ReleaseRequest{CommandID: *command, RunID: id, ExpectedControlEpoch: *epoch, Stops: refs, Reason: *reason})
		if err != nil {
			return err
		}
		return c.commandResult(result)
	case "waivers":
		if err := parse(f, args[2:]); err != nil {
			return err
		}
		view, err := e.View(ctx, id)
		if err != nil {
			return err
		}
		return c.emit(prifly.WaiverView(view.Run))
	case "waive":
		step := f.String("step", "", "")
		checkID := f.String("check-id", "", "")
		checkVersion := f.String("check-version", "", "")
		checkDigest := f.String("check-digest", "", "")
		if err := parse(f, args[2:]); err != nil {
			return err
		}
		if *step == "" || *checkID == "" || *checkVersion == "" || *checkDigest == "" || *reason == "" {
			return usageError("run waive RUN_ID --step STEP --check-id ID --check-version X.Y.Z --check-digest DIGEST --reason TEXT")
		}
		if *command == "" {
			*command = commandID()
		}
		result, err := e.Waive(ctx, prifly.WaiveRequest{CommandID: *command, RunID: id, StepID: *step,
			CheckRef: flow.Ref{ID: *checkID, Version: *checkVersion, Digest: *checkDigest}, Reason: *reason})
		if err != nil {
			return err
		}
		return c.commandResult(result)
	case "resolve":
		attempt := f.String("attempt", "", "uncertain attempt to resolve")
		check := f.String("check", "", "uncertain check to resolve")
		outcome := f.String("outcome", "", "not_applied or applied")
		testReport := f.String("test-report", "", "confirmed recovery JSON for an applied cloud test attempt")
		version := f.Int64("expected-version", -1, "")
		if err := parse(f, args[2:]); err != nil {
			return err
		}
		if *reason == "" || *outcome == "" {
			return usageError("run resolve requires (--attempt ID|--check ID) --outcome not_applied|applied --reason TEXT")
		}
		if *command == "" {
			*command = commandID()
		}
		if *version < 0 {
			view, err := e.View(ctx, id)
			if err != nil {
				return err
			}
			*version = view.RunVersion
		}
		var report []byte
		if *testReport != "" {
			data, err := readFile(*testReport, prifly.MaxArtifactBytes)
			if err != nil {
				return err
			}
			if len(data) == 0 {
				return usageError("run resolve requires a nonempty test report")
			}
			report = data
		}
		result, err := e.ResolveObligationWithTestReport(ctx, id, *command, *attempt, *check, *outcome, *reason, *version, report)
		if err != nil {
			return err
		}
		return c.commandResult(result)
	case "reopen":
		version := f.Int64("expected-version", -1, "")
		if err := parse(f, args[2:]); err != nil {
			return err
		}
		if *version < 0 || *reason == "" {
			return usageError("reopen requires --expected-version N --reason TEXT")
		}
		if *command == "" {
			*command = commandID()
		}
		result, err := e.Reopen(ctx, id, *command, *reason, *version)
		if err != nil {
			return err
		}
		return c.commandResult(result)
	case "resume":
		version := f.Int64("expected-version", -1, "")
		if err := parse(f, args[2:]); err != nil {
			return err
		}
		if *version < 0 || *reason == "" {
			return usageError("resume requires --expected-version N --reason TEXT; release active stops separately")
		}
		if *command == "" {
			*command = commandID()
		}
		result, err := e.Resume(ctx, id, *command, *reason, *version)
		if err != nil {
			return err
		}
		return c.commandResult(result)
	default:
		// What this build does not do belongs in the help, not in the answer to a
		// mistyped name: a reader who asked "run show" was told about automatic
		// retry, which is not what they got wrong.
		return operationError("run", args)
	}
}

// A grant bounds when a decision is made, never who may hold the object: it
// cannot deliver a right its subject does not already have.
func (c *cli) grant(ctx context.Context, e *prifly.Engine, args []string) error {
	if len(args) == 0 {
		return operationError("grant", args)
	}
	f := flags("grant " + args[0])
	command := f.String("command-id", "", "")
	reason := f.String("reason", "", "")
	id := f.String("id", "", "")
	switch args[0] {
	case "list":
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		control, _, err := e.Control(ctx)
		if err != nil {
			return err
		}
		return c.emit(e.ControlGrantView(control))
	case "issue":
		subject := f.String("subject", "", "")
		capabilities := stringsFlag{}
		f.Var(&capabilities, "capability", "control operation this grant delegates")
		resources := stringsFlag{}
		f.Var(&resources, "resource", "exact action resource scope JSON file (repeatable)")
		operations := f.Int64("max-operations", 0, "")
		lifetime := f.Int64("lifetime-ms", 0, "")
		approvals := stringsFlag{}
		f.Var(&approvals, "approval", "")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *subject == "" || len(capabilities) == 0 || *operations < 1 || *lifetime < 1 || *reason == "" {
			return usageError("grant issue requires --subject ID --capability OP --max-operations N --lifetime-ms MS --reason TEXT")
		}
		if *command == "" {
			*command = commandID()
		}
		scopes := make([]prifly.ResourceIdentity, 0, len(resources))
		for _, path := range resources {
			var resource prifly.ResourceIdentity
			if err := readJSON(c.requestFile(path), &resource); err != nil {
				return err
			}
			scopes = append(scopes, resource)
		}
		result, err := e.IssueControlGrant(ctx, prifly.ControlGrantRequest{CommandID: *command, SubjectID: *subject, Capabilities: capabilities, ResourceScopes: scopes, MaxOperations: *operations, LifetimeMS: *lifetime, Approvals: approvals, Reason: *reason})
		if err != nil {
			return err
		}
		return c.authorityResult(result)
	case "revoke":
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *id == "" || *reason == "" {
			return usageError("grant revoke requires --id GRANT --reason TEXT")
		}
		if *command == "" {
			*command = commandID()
		}
		result, err := e.RevokeControlGrant(ctx, prifly.ControlGrantRevoke{CommandID: *command, GrantID: *id, Reason: *reason})
		if err != nil {
			return err
		}
		return c.authorityResult(result)
	}
	return operationError("grant", args)
}

// An approval is a decision about one exact protected payload, not a switch.
// Its quorum and independence are frozen when it is opened.
// capacity reads or changes how many attempts this authority admits at once.
// The number a workflow declares is a separate statement; the smaller governs.
func (c *cli) capacity(ctx context.Context, e *prifly.Engine, args []string) error {
	if len(args) == 0 {
		return operationError("capacity", args)
	}
	f := flags("capacity " + args[0])
	switch args[0] {
	case "show":
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		capacity, held, err := e.AdmissionCapacity(ctx)
		if err != nil {
			return err
		}
		queue, err := e.AdmissionQueue(ctx)
		if err != nil {
			return err
		}
		// The same derived answer --prepare carries, but with no preconditions:
		// a caller who only wants to know whether the next start would be
		// refused should not have to review a launch, and until 0.13.10 the only
		// way to learn it was to attempt a start -- which creates and queues a
		// Run, so the question changed its own answer.
		admission := projectAdmissionState(capacity, len(held), len(queue))
		resources, err := e.HeldResources(ctx)
		if err != nil {
			return err
		}
		// Which exclusive resource each held attempt holds: the answer to
		// "why does my stage wait" when capacity itself has room.
		return c.emit(map[string]any{"schema_version": "1", "capacity": capacity, "held": held, "waiting": queue, "available": admission.Available, "would_refuse": admission.WouldRefuse, "resources": resources})
	case "set":
		capacity := f.Int64("capacity", 0, "attempts admitted at once")
		reason := f.String("reason", "", "")
		command := f.String("command-id", "", "")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		// Whether the flag was given is asked of the parser, not guessed from
		// its value: with zero as the default an explicit --capacity 0 was
		// indistinguishable from an absent flag, so it was answered with the
		// form of the command while the question was about the number. Any
		// value now reaches the engine, which owns the range and names it
		// ("qualified for 1 to N attempts at once"). A sentinel default would
		// only have moved the confusion onto whichever number it took.
		given := false
		f.Visit(func(set *flag.Flag) {
			if set.Name == "capacity" {
				given = true
			}
		})
		if !given || *reason == "" {
			return usageError("capacity set requires --capacity N --reason TEXT")
		}
		if *command == "" {
			*command = commandID()
		}
		result, err := e.SetAdmissionCapacity(ctx, prifly.CapacityRequest{CommandID: *command, Capacity: *capacity, Reason: *reason})
		if err != nil {
			return err
		}
		return c.authorityResult(result)
	}
	return operationError("capacity", args)
}

func (c *cli) approval(ctx context.Context, e *prifly.Engine, args []string) error {
	if len(args) == 0 {
		return operationError("approval", args)
	}
	f := flags("approval " + args[0])
	command := f.String("command-id", "", "")
	reason := f.String("reason", "", "")
	id := f.String("id", "", "")
	switch args[0] {
	case "list":
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		control, _, err := e.Control(ctx)
		if err != nil {
			return err
		}
		return c.emit(e.ControlApprovalView(control))
	case "policy":
		operations := stringsFlag{}
		f.Var(&operations, "operation", "control operation that requires approval")
		quorum := f.Int("quorum", 1, "")
		independence := f.String("independence", "different_from_proposer", "")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *reason == "" {
			return usageError("approval policy requires --reason TEXT")
		}
		if *command == "" {
			*command = commandID()
		}
		result, err := e.SetControlApprovalPolicy(ctx, prifly.ControlApprovalPolicyRequest{CommandID: *command, Operations: operations, Quorum: *quorum, Independence: *independence, Reason: *reason})
		if err != nil {
			return err
		}
		return c.authorityResult(result)
	case "request":
		operation := f.String("operation", "", "")
		digest := f.String("intent-digest", "", "")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *operation == "" || *digest == "" || *reason == "" {
			return usageError("approval request requires --operation OP --intent-digest DIGEST --reason TEXT")
		}
		if *command == "" {
			*command = commandID()
		}
		result, err := e.RequestControlApproval(ctx, prifly.ApprovalRequest{CommandID: *command, Operation: *operation, IntentDigest: *digest, Reason: *reason})
		if err != nil {
			return err
		}
		return c.authorityResult(result)
	case "decide":
		decision := f.String("decision", "", "approve or reject")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *id == "" || *decision == "" || *reason == "" {
			return usageError("approval decide requires --id APPROVAL --decision approve|reject --reason TEXT")
		}
		if *command == "" {
			*command = commandID()
		}
		result, err := e.DecideControlApproval(ctx, prifly.ApprovalDecision{CommandID: *command, ApprovalID: *id, Decision: *decision, Reason: *reason})
		if err != nil {
			return err
		}
		return c.authorityResult(result)
	case "revoke":
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *id == "" || *reason == "" {
			return usageError("approval revoke requires --id APPROVAL --reason TEXT")
		}
		if *command == "" {
			*command = commandID()
		}
		result, err := e.RevokeControlApproval(ctx, prifly.ApprovalRevoke{CommandID: *command, ApprovalID: *id, Reason: *reason})
		if err != nil {
			return err
		}
		return c.authorityResult(result)
	}
	return operationError("approval", args)
}

// The host is not a process this authority started, so it reads its task and
// reports through explicit commands rather than through a pipe we own.
func (c *cli) session(ctx context.Context, e *prifly.Engine, args []string) error {
	if len(args) == 0 {
		return operationError("session", args)
	}
	f := flags("session " + args[0])
	run := f.String("run", "", "")
	switch args[0] {
	case "task":
		// A Run may hold several handoffs at once, so a host names the attempt
		// it came for. Without a name it gets the first, and --all shows every
		// outstanding one rather than implying there is only this one.
		attempt := f.String("attempt", "", "the outstanding attempt this host came for")
		all := f.Bool("all", false, "list every outstanding handoff")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *run == "" {
			return usageError("session task requires --run RUN_ID")
		}
		if *all {
			tasks, err := e.HandOverSessionTasks(ctx, *run)
			if err != nil {
				return err
			}
			return c.emit(map[string]any{"schema_version": "1", "run_id": *run, "tasks": tasks})
		}
		task, err := e.HandOverSessionTask(ctx, *run, *attempt)
		if err != nil {
			return err
		}
		return c.emit(task)
	case "attach":
		file := f.String("file", "", "attachment command")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *file == "" {
			return usageError("session attach requires --file COMMAND.json")
		}
		data, err := readFile(*file, prifly.MaxDefinitionBytes)
		if err != nil {
			return err
		}
		cmd, err := prifly.ParseAttachment(data)
		if err != nil {
			return err
		}
		result, err := e.AttachSession(ctx, cmd)
		if err != nil {
			return err
		}
		return c.commandResult(result)
	case "publish":
		file := f.String("file", "", "")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *file == "" {
			return usageError("session publish requires --file COMMAND.json")
		}
		data, err := readFile(*file, prifly.MaxDefinitionBytes)
		if err != nil {
			return err
		}
		command, err := prifly.ParsePublishCommand(data)
		if err != nil {
			return usageError("Invalid closed publication request")
		}
		result, err := e.PublishSessionPublication(ctx, command)
		if err != nil {
			return err
		}
		return c.commandResult(result)
	case "action":
		file := f.String("file", "", "")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *file == "" {
			return usageError("session action requires --file COMMAND.json")
		}
		data, err := readFile(*file, prifly.MaxDefinitionBytes)
		if err != nil {
			return err
		}
		command, err := prifly.ParseProposeActionCommand(data)
		if err != nil {
			return usageError("Invalid closed action proposal")
		}
		result, err := e.ProposeSessionAction(ctx, command)
		if err != nil {
			return err
		}
		return c.commandResult(result)
	case "submit":
		file := f.String("file", "", "")
		// The report's shape was reachable only through prose, so a host that
		// had done the work still lost the attempt to the form of the answer.
		// The skeleton is printed from the outstanding handoff itself, which is
		// the only place the identities and the admitted output slots exist.
		template := f.Bool("template", false, "print the submission skeleton for one outstanding handoff instead of reporting")
		attempt := f.String("attempt", "", "the outstanding attempt the skeleton is for")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *template {
			if *file != "" {
				return usageError("session submit --template prints a skeleton and reads no --file")
			}
			if *run == "" {
				return usageError("session submit --template requires --run RUN_ID")
			}
			task, err := e.SessionTask(ctx, *run, *attempt)
			if err != nil {
				return err
			}
			skeleton, err := task.SubmissionTemplate()
			if err != nil {
				return err
			}
			// Which questions the step met is the host's to say, so the
			// skeleton leaves it out; a host reading only the skeleton could not
			// tell the field was owed, or where it goes. On stderr, so the
			// skeleton on stdout stays the exact document to fill.
			if task.QuestionReport == prifly.QuestionReportRequired {
				fmt.Fprintln(c.errout, `session submit: this task requires "answered_questions" at the top level of the report, beside "result": every question the step met with its answer and basis, or [] when there was none`)
			}
			return c.emit(skeleton)
		}
		// A report names its attempt inside the file it carries. Accepting a
		// second name here and ignoring it is how a host reports for the wrong
		// attempt and is told nothing.
		if *attempt != "" {
			return usageError("session submit --attempt belongs to --template; a report names its attempt inside SUBMISSION.json")
		}
		if *file == "" {
			return usageError("session submit requires --file SUBMISSION.json, or --template --run RUN_ID for its shape")
		}
		var submission prifly.SessionSubmission
		if _, err := readJSONBytes(*file, &submission); err != nil {
			return err
		}
		result, err := e.SubmitSession(ctx, submission)
		if err != nil {
			return err
		}
		return c.commandResult(result)
	case "take":
		attempt := f.String("attempt", "", "")
		host := f.String("host", "", "receiving agent identifier")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *run == "" || *attempt == "" {
			return usageError("session take requires --run RUN_ID --attempt ATTEMPT_ID")
		}
		result, err := e.TakeSessionAs(ctx, *run, *attempt, *host)
		if err != nil {
			return err
		}
		return c.commandResult(result)
	case "disconnect":
		attempt := f.String("attempt", "", "")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *run == "" || *attempt == "" {
			return usageError("session disconnect requires --run RUN_ID --attempt ATTEMPT_ID")
		}
		result, err := e.MarkSessionDisconnected(ctx, *run, *attempt)
		if err != nil {
			return err
		}
		return c.commandResult(result)
	}
	return operationError("session", args)
}

// A claim is authority state, so a crashed session leaves an owned record
// instead of an anonymous directory nobody is allowed to remove.
func (c *cli) claims(ctx context.Context, e *prifly.Engine, args []string) error {
	if len(args) == 0 {
		return operationError("claim", args)
	}
	f := flags("claim " + args[0])
	command := f.String("command-id", "", "")
	switch args[0] {
	case "list":
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		record, err := e.Claims(ctx)
		if err != nil {
			return err
		}
		return c.emit(prifly.ClaimView(record))
	case "create-set":
		repositories := stringsFlag{}
		f.Var(&repositories, "repository", "git repository to claim (repeat for an atomic set)")
		base := f.String("base", "HEAD", "")
		owner := f.String("owner", "", "run or session identity that owns the claims")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if len(repositories) == 0 || *owner == "" {
			return usageError("claim create-set requires --repository DIR (repeatable) --owner ID")
		}
		if *command == "" {
			*command = commandID()
		}
		requests := []prifly.ClaimRequest{}
		for _, repository := range repositories {
			requests = append(requests, prifly.ClaimRequest{Repository: repository, BaseRef: *base, OwnerID: *owner})
		}
		claims, err := e.ClaimWorktrees(ctx, *command, requests)
		if err != nil {
			return err
		}
		return c.emit(map[string]any{"schema_version": "foundation-claims/1", "claims": claims})
	case "create":
		repository := f.String("repository", "", "git repository to claim a worktree from")
		base := f.String("base", "HEAD", "")
		owner := f.String("owner", "", "run or session identity that owns the claim")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *repository == "" || *owner == "" {
			return usageError("claim create requires --repository DIR --owner ID")
		}
		if *command == "" {
			*command = commandID()
		}
		claim, err := e.ClaimWorktree(ctx, prifly.ClaimRequest{CommandID: *command, Repository: *repository, BaseRef: *base, OwnerID: *owner})
		if err != nil {
			return err
		}
		return c.emit(map[string]any{"schema_version": "foundation-claim/1", "claim": claim})
	case "heartbeat":
		id := f.String("id", "", "")
		generation := f.Int64("generation", 0, "")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *id == "" || *generation < 1 {
			return usageError("claim heartbeat requires --id CLAIM --generation N")
		}
		if *command == "" {
			*command = commandID()
		}
		claim, err := e.HeartbeatClaim(ctx, prifly.ClaimHeartbeatRequest{CommandID: *command, ClaimID: *id, Generation: *generation})
		if err != nil {
			return err
		}
		return c.emit(map[string]any{"schema_version": "foundation-claim/1", "claim": claim})
	case "release":
		id := f.String("id", "", "")
		generation := f.Int64("generation", 0, "")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *id == "" || *generation < 1 {
			return usageError("claim release requires --id CLAIM --generation N")
		}
		if *command == "" {
			*command = commandID()
		}
		claim, err := e.ReleaseWorktree(ctx, prifly.ClaimReleaseRequest{CommandID: *command, ClaimID: *id, Generation: *generation})
		if err != nil {
			return err
		}
		return c.emit(map[string]any{"schema_version": "foundation-claim/1", "claim": claim})
	}
	return operationError("claim", args)
}

// Import checks and registers; it never runs anything the package carries.
func (c *cli) packages(ctx context.Context, e *prifly.Engine, args []string) error {
	if len(args) == 0 {
		return operationError("package", args)
	}
	if args[0] == "schema-migration" {
		return c.schemaMigration(ctx, e, args[1:])
	}
	f := flags("package " + args[0])
	switch args[0] {
	case "list":
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		listing, err := e.PackageListing(ctx)
		if err != nil {
			return err
		}
		return c.emit(listing)
	case "inspect":
		refFile := f.String("ref", "", "exact package ImmutableRef JSON file")
		component := f.String("component", "", "declared ID of one component an installed package carries")
		fromPackage := f.String("package", "", "ID@VERSION of the installed package to read the component from")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *component != "" {
			if *refFile != "" {
				return usageError("package inspect reads either --ref FILE or --component ID, not both")
			}
			// The shape of a declared output slot lives in the package that
			// declared it. Without this the operator reads it as a file inside
			// the authority, which is storage, not a contract.
			definition, body, err := e.PackageComponent(ctx, *component, *fromPackage)
			if err != nil {
				return err
			}
			return c.emit(packageComponentView(definition, body))
		}
		if *refFile == "" {
			return usageError("package inspect requires --ref FILE with an ImmutableRef, or --component ID")
		}
		var ref flow.Ref
		if err := readJSON(c.requestFile(*refFile), &ref); err != nil {
			return err
		}
		data, _ := json.Marshal(ref)
		if err := flow.ValidateProtocol("ImmutableRef", data); err != nil {
			return err
		}
		inspection, err := e.InspectPackage(ctx, ref)
		if err != nil {
			return err
		}
		return c.emit(inspection)
	case "verify":
		id := f.String("id", "", "")
		version := f.String("version", "", "")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *id == "" || *version == "" {
			return usageError("package verify requires --id ID --version X.Y.Z")
		}
		report, err := e.VerifyPackage(ctx, *id, *version)
		if err != nil {
			return err
		}
		return c.emit(report)
	case "remove", "quarantine", "revoke", "restore":
		id := f.String("id", "", "")
		version := f.String("version", "", "")
		reason := f.String("reason", "", "")
		command := f.String("command-id", "", "")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *id == "" || *version == "" || *reason == "" {
			return usageError("package " + args[0] + " requires --id ID --version X.Y.Z --reason TEXT")
		}
		if *command == "" {
			*command = commandID()
		}
		status := map[string]string{"remove": "removed", "quarantine": "quarantined", "revoke": "revoked", "restore": "trusted"}[args[0]]
		result, err := e.SetPackageStatus(ctx, prifly.PackageLifecycleRequest{CommandID: *command, ID: *id, Version: *version, Status: status, Reason: *reason})
		if err != nil {
			return err
		}
		return c.authorityResult(result)
	case "trust-root":
		id := f.String("id", "", "")
		key := f.String("public-key", "", "hex ed25519 public key")
		note := f.String("note", "", "")
		remove := f.Bool("remove", false, "")
		reason := f.String("reason", "", "")
		command := f.String("command-id", "", "")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *id == "" || *reason == "" || (!*remove && *key == "") {
			return usageError("package trust-root requires --id ID --public-key HEX --reason TEXT, or --id ID --remove --reason TEXT")
		}
		if *command == "" {
			*command = commandID()
		}
		result, err := e.SetTrustRoot(ctx, prifly.TrustRootRequest{CommandID: *command, ID: *id, PublicKey: *key, Note: *note, Remove: *remove, Reason: *reason})
		if err != nil {
			return err
		}
		return c.authorityResult(result)
	case "import":
		dir := f.String("dir", "", "sealed package source directory")
		archive := f.String("archive", "", "sealed package archive")
		signature := f.String("signature", "", "detached signature over the manifest digest")
		reason := f.String("reason", "", "")
		command := f.String("command-id", "", "")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if (*dir == "") == (*archive == "") || *reason == "" {
			return usageError("package import requires exactly one of --dir DIR or --archive FILE, plus --reason TEXT")
		}
		if *command == "" {
			*command = commandID()
		}
		request := prifly.PackageImportRequest{CommandID: *command, Directory: *dir, Reason: *reason}
		var result local.AuthorityApplyResult
		var err error
		if *archive != "" {
			result, err = e.ImportPackageArchive(ctx, request, *archive, *signature)
		} else {
			result, err = e.ImportPackage(ctx, request)
		}
		if err != nil {
			return err
		}
		return c.authorityResult(result)
	}
	return operationError("package", args)
}

// Authority control is separate from a Run: an installation or project stop has
// no run id, and releasing it consumes a ControlIntent instead of inventing one.
func (c *cli) control(ctx context.Context, e *prifly.Engine, args []string) error {
	if len(args) == 0 {
		return operationError("control", args)
	}
	f := flags("control " + args[0])
	scope := f.String("scope", "project", "installation or project")
	command := f.String("command-id", "", "")
	reason := f.String("reason", "", "")
	switch args[0] {
	case "status":
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		control, version, err := e.Control(ctx)
		if err != nil {
			return err
		}
		return c.emit(map[string]any{"schema_version": "foundation-control/1", "control_version": version, "control": control})
	case "stop":
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *reason == "" {
			return usageError("--reason is required for a control stop")
		}
		if *command == "" {
			*command = commandID()
		}
		result, err := e.RestrictControl(ctx, prifly.ControlRestrictRequest{CommandID: *command, Scope: *scope, Reason: *reason})
		if err != nil {
			return err
		}
		return c.authorityResult(result)
	case "release":
		epoch := f.Int64("expected-epoch", -1, "")
		stops := stringsFlag{}
		approvals := stringsFlag{}
		f.Var(&stops, "stop", "")
		f.Var(&approvals, "approval", "approval consumed by this release")
		grant := f.String("grant", "", "grant this release draws one operation from")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *epoch < 0 || len(stops) == 0 || *reason == "" {
			return usageError("control release requires --expected-epoch N --stop ID:GENERATION --reason TEXT")
		}
		refs := []prifly.StopGeneration{}
		for _, s := range stops {
			idx := strings.LastIndex(s, ":")
			if idx < 1 {
				return usageError("--stop must contain ID:GENERATION")
			}
			generation, err := strconv.ParseInt(s[idx+1:], 10, 64)
			if err != nil || generation < 1 {
				return usageError("invalid stop generation")
			}
			refs = append(refs, prifly.StopGeneration{ID: s[:idx], Generation: generation})
		}
		if *command == "" {
			*command = commandID()
		}
		result, err := e.ReleaseControl(ctx, prifly.ControlReleaseRequest{CommandID: *command, Scope: *scope, ExpectedControlEpoch: *epoch, Stops: refs, Approvals: approvals, GrantID: *grant, Reason: *reason})
		if err != nil {
			return err
		}
		return c.authorityResult(result)
	}
	return operationError("control", args)
}

func authorityResponse(result local.AuthorityApplyResult) map[string]any {
	return map[string]any{"schema_version": "foundation-control-command/1", "duplicate": result.Duplicate, "receipt": result.Receipt}
}

// A command that was recorded and rejected did not happen. Printing its receipt
// and exiting zero said the opposite to every driver that reads $?, and the
// exit-codes topic had promised that zero means the command was carried out.
// The rejection keeps its own stable code, so it classifies exactly as the same
// refusal raised any other way; the receipt is still the record of the attempt,
// so its command id travels in the refusal instead of being lost with stdout.
func recordedRejection(rejection *local.Rejection, receiptID string) error {
	return local.Reject(rejection.Code, rejection.Message+"; recorded as command "+strconv.Quote(receiptID))
}

// coreBuildNote reports that a Run was started by a different build than the
// one reading it now. Nothing refuses the change: a Run executes the semantics
// of its own recorded state version, not of the binary, and continuing an
// unfinished Run with a repaired build is the ordinary reason to upgrade. It
// was simply invisible — core_build is written at creation and compared
// nowhere.
func coreBuildNote(build string) string {
	if build == "" || build == prifly.Version {
		return ""
	}
	return "note: this Run was started by core build " + build + " and is being driven by " + prifly.Version + "; its recorded state version still decides its semantics"
}

// packageComponentView returns a component's bytes in the shape they are in. A
// context is prose, not JSON, and wrapping it in a RawMessage made the whole
// response unmarshalable: the reader asking for the instructions of their own
// step got a bare "json" refusal with no pointer and read the file out of the
// authority by hand.
func packageComponentView(definition prifly.Definition, body []byte) map[string]any {
	view := map[string]any{"schema_version": "foundation-package-component/1", "ref": definition.Ref, "kind": definition.Kind, "path": definition.Path}
	if json.Valid(body) {
		view["component"] = json.RawMessage(body)
		return view
	}
	view["component_text"] = string(body)
	return view
}

func (c *cli) commandResult(result local.ApplyResult) error {
	if result.Receipt.Rejection != nil {
		return recordedRejection(result.Receipt.Rejection, result.Receipt.ID)
	}
	return c.emit(commandResponse(result))
}

func (c *cli) authorityResult(result local.AuthorityApplyResult) error {
	if result.Receipt.Rejection != nil {
		return recordedRejection(result.Receipt.Rejection, result.Receipt.ID)
	}
	return c.emit(authorityResponse(result))
}

type stringsFlag []string

func (s *stringsFlag) String() string     { return strings.Join(*s, ",") }
func (s *stringsFlag) Set(v string) error { *s = append(*s, v); return nil }
func commandResponse(result local.ApplyResult) map[string]any {
	return map[string]any{"schema_version": "foundation-command/1", "duplicate": result.Duplicate, "receipt": result.Receipt}
}

func readFile(path string, limit int64) ([]byte, error) {
	if path == "-" {
		b, err := io.ReadAll(io.LimitReader(os.Stdin, limit+1))
		if int64(len(b)) > limit {
			return nil, local.ErrBlobLimit
		}
		return b, err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, local.ErrUnsafePath
	}
	if st.Size() > limit {
		return nil, local.ErrBlobLimit
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, local.ErrBlobLimit
	}
	return b, err
}
func readJSON(path string, target any) error { _, err := readJSONBytes(path, target); return err }
func readJSONBytes(path string, target any) ([]byte, error) {
	b, err := readFile(path, prifly.MaxDefinitionBytes)
	if err != nil {
		return nil, err
	}
	b, err = flow.Canonical(b)
	if err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		return nil, usageError("Invalid closed JSON request; check field names and value types")
	}
	return b, nil
}
func (c *cli) requestFile(path string) string {
	if path == "-" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(c.project, path)
}
func (c *cli) ref(args []string) error {
	if len(args) < 1 {
		return usageError("ref FILE --id ID --version SEMVER [--raw-text]")
	}
	path := args[0]
	f := flags("ref")
	id := f.String("id", "", "")
	version := f.String("version", "", "")
	rawText := f.Bool("raw-text", false, "hash exact UTF-8 resource bytes")
	if err := parse(f, args[1:]); err != nil {
		return err
	}
	if *id == "" || *version == "" {
		return usageError("ref requires --id and --version")
	}
	b, err := readFile(c.requestFile(path), prifly.MaxDefinitionBytes)
	if err != nil {
		return err
	}
	var digest string
	if *rawText {
		if !utf8.Valid(b) {
			return &flow.Problem{Code: "invalid_unicode", Message: "Raw text resource must contain valid UTF-8 bytes."}
		}
		// This computes an identity only. Registry3 declares the resource's
		// encoding/media type explicitly; the flag grants no execution rights.
		digest = fmt.Sprintf("sha256:%x", sha256.Sum256(b))
	} else {
		format := "json"
		if strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml") {
			format = "yaml"
		}
		var data []byte
		var err error
		if format == "yaml" {
			data, err = flow.ReferenceYAMLJSONBytes(b)
		} else {
			data, err = flow.JSONBytes(b, format)
		}
		if err != nil {
			return err
		}
		digest, err = flow.Digest(data)
		if err != nil {
			return err
		}
	}
	ref := flow.Ref{ID: *id, Version: *version, Digest: digest}
	data, _ := json.Marshal(ref)
	if err := flow.ValidateProtocol("ImmutableRef", data); err != nil {
		return err
	}
	return c.emit(ref)
}
func (c *cli) source(e *prifly.Engine, args []string) error {
	if len(args) == 0 || args[0] != "import" {
		return usageError("source import requires --file FILE and --type json|blob")
	}
	f := flags("source import")
	file := f.String("file", "", "explicit source file")
	format := f.String("type", "", "json or blob")
	schemaFile := f.String("schema-ref", "", "exact JSON schema reference file")
	media := f.String("media-type", "", "content media type")
	identity := f.String("external-identity", "", "declared external identity")
	version := f.String("external-version", "", "declared external version")
	scope := f.String("external-scope", "", "declared external scope, not acquisition permission")
	if err := parse(f, args[1:]); err != nil {
		return err
	}
	if *file == "" || (*format != "json" && *format != "blob") {
		return usageError("source import requires --file FILE and --type json|blob")
	}
	var schema *flow.Ref
	if *schemaFile != "" {
		schema = &flow.Ref{}
		if err := readJSON(c.requestFile(*schemaFile), schema); err != nil {
			return err
		}
	}
	artifact, err := e.ImportSource(prifly.SourceImportOptions{
		Path: *file, Format: *format, SchemaRef: schema, MediaType: *media,
		ExternalIdentity: *identity, ExternalVersion: *version, ExternalScope: *scope,
	})
	if err != nil {
		return err
	}
	// The returned artifact describes the SourceSnapshot. Its content_ref
	// points to the separately sealed source bytes; neither is a live locator.
	return c.emit(map[string]any{"schema_version": "foundation-artifact/1", "ref": artifact.Ref(), "artifact": artifact})
}

func (c *cli) artifact(ctx context.Context, e *prifly.Engine, args []string) error {
	// Checked before --ref is read, for the same reason as action above.
	if len(args) == 0 || !slices.Contains(operationForms("artifact"), args[0]) {
		return operationError("artifact", args)
	}
	f := flags("artifact " + args[0])
	if args[0] == "attachments" {
		run := f.String("run", "", "Run ID")
		if err := parse(f, args[1:]); err != nil {
			return err
		}
		if *run == "" {
			return usageError("artifact attachments requires --run RUN_ID")
		}
		index, err := e.Attachments(ctx, *run)
		if err != nil {
			return err
		}
		return c.emit(index)
	}
	file := f.String("file", "", "")
	refFile := f.String("ref", "", "")
	schemaFile := f.String("schema-ref", "", "")
	format := f.String("type", "blob", "")
	media := f.String("media-type", "", "")
	output := f.String("output", "", "")
	if err := parse(f, args[1:]); err != nil {
		return err
	}
	if args[0] == "import" {
		if *file == "" {
			return usageError("artifact import requires --file")
		}
		var schema *flow.Ref
		if *schemaFile != "" {
			schema = &flow.Ref{}
			if err := readJSON(c.requestFile(*schemaFile), schema); err != nil {
				return err
			}
		}
		mediaArgs := []string{}
		if *media != "" {
			mediaArgs = append(mediaArgs, *media)
		}
		a, err := e.ImportArtifact(*file, *format, schema, mediaArgs...)
		if err != nil {
			return err
		}
		return c.emit(map[string]any{"schema_version": "foundation-artifact/1", "ref": a.Ref(), "artifact": a})
	}
	if *refFile == "" {
		return usageError("artifact inspect/export requires --ref FILE with an ArtifactRef")
	}
	var ref prifly.ArtifactRef
	if err := readJSON(c.requestFile(*refFile), &ref); err != nil {
		return err
	}
	switch args[0] {
	case "inspect":
		a, _, err := e.Artifact(ref)
		if err != nil {
			return err
		}
		return c.emit(map[string]any{"schema_version": "foundation-artifact/1", "ref": ref, "artifact": a})
	case "export":
		if *output == "" {
			return usageError("artifact export requires --output (existing files are never overwritten)")
		}
		if err := e.ExportArtifact(ref, *output); err != nil {
			return err
		}
		return c.emit(map[string]any{"schema_version": "foundation-export/1", "ref": ref, "output": *output, "exported": true})
	default:
		return operationError("artifact", args)
	}
}
func (c *cli) telemetry(ctx context.Context, e *prifly.Engine, args []string) error {
	if len(args) == 0 {
		return usageError("telemetry query --file QUERY.json or telemetry catalog")
	}
	f := flags("telemetry")
	file := f.String("file", "", "")
	if err := parse(f, args[1:]); err != nil {
		return err
	}
	var q prifly.TelemetryQuery
	if args[0] == "catalog" {
		if err := json.Unmarshal([]byte(`{"schema_version":"telemetry-query/1","mode":"catalog"}`), &q); err != nil {
			return err
		}
	} else if args[0] == "query" && *file != "" {
		if err := readJSON(c.requestFile(*file), &q); err != nil {
			return err
		}
	} else {
		return usageError("telemetry query requires --file; compare/profiling/exporter backends are unsupported")
	}
	result, err := e.Telemetry(ctx, q)
	if err != nil {
		return err
	}
	return c.emit(result)
}
func (c *cli) step(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError("step requires publish --file COMMAND.json or status")
	}
	f := flags("step")
	file := f.String("file", "", "")
	if err := parse(f, args[1:]); err != nil {
		return err
	}
	socket, token := os.Getenv("PRIFLY_SOCKET"), os.Getenv("PRIFLY_TOKEN")
	if socket == "" || token == "" {
		return usageError("Step commands require an admitted step's PRIFLY_SOCKET and PRIFLY_TOKEN")
	}
	method, path := http.MethodGet, "/status"
	var body io.Reader
	if args[0] == "attach" {
		if *file == "" {
			return usageError("step attach requires --file COMMAND.json")
		}
		var cmd prifly.AttachmentCommand
		data, err := readJSONBytes(*file, &cmd)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
		method, path = http.MethodPost, "/attach"
	} else if args[0] == "publish" {
		if *file == "" {
			return usageError("step publish requires --file")
		}
		var cmd prifly.PublishCommand
		b, err := readJSONBytes(*file, &cmd)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
		method, path = http.MethodPost, "/publish"
	} else if args[0] != "status" {
		return usageError("Unsupported step operation; lifecycle is owned by the core")
	} else {
		values := url.Values{"run_id": {os.Getenv("PRIFLY_RUN_ID")}, "step_instance_id": {os.Getenv("PRIFLY_STEP_ID")}, "attempt_id": {os.Getenv("PRIFLY_ATTEMPT_ID")}, "envelope_digest": {os.Getenv("PRIFLY_ENVELOPE_DIGEST")}}
		path += "?" + values.Encode()
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	timeout := 5 * time.Second
	if path == "/attach" {
		timeout = 45 * time.Second
	}
	client := &http.Client{Transport: transport, Timeout: timeout}
	req, err := http.NewRequestWithContext(ctx, method, "http://prifly"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	response, err := client.Do(req)
	if err != nil {
		return &prifly.Fault{Code: "step_transport_unavailable", Message: "no receipt received; do not invent an acknowledgement"}
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	if err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if path == "/attach" {
			var problem prifly.Problem
			if json.Unmarshal(data, &problem) == nil && problem.Code != "" {
				return &prifly.Fault{Code: problem.Code, Message: problem.Message}
			}
		}
		return &prifly.Fault{Code: "step_publication_rejected", Message: "inspect the publication contract and current attempt"}
	}
	if !json.Valid(data) {
		return &prifly.Fault{Code: "invalid_transport_response", Message: "expected JSON receipt"}
	}
	return c.emit(json.RawMessage(data))
}

// runListVersion is the document run list answers with.
const runListVersion = "run-list/1"

// defaultRunListLimit keeps the answer to a screen; --limit widens it.
const defaultRunListLimit = 20

type runListEntry struct {
	RunID        string  `json:"run_id"`
	WorkflowID   string  `json:"workflow_id"`
	Status       string  `json:"status"`
	Outcome      *string `json:"outcome"`
	Created      string  `json:"created"`
	AwaitingHost bool    `json:"awaiting_host"`
	Subject      string  `json:"subject,omitempty"`
}

// runList names the Runs of this authority. A pilot needing the id of its own
// Run found it through capacity show's held slots: run list was refused as
// "not a run operation", and nothing else listed them outside the monitor. It
// reads the same summaries the monitor does, so there is one way to list Runs.
func (c *cli) runList(ctx context.Context, e *prifly.Engine, args []string) error {
	f := flags("run list")
	limit := f.Int("limit", defaultRunListLimit, "how many Runs to show, newest first")
	if err := parse(f, args); err != nil {
		return err
	}
	if *limit < 1 {
		return usageError("run list --limit takes a positive count")
	}
	entries := []runListEntry{}
	after := ""
	for {
		revisions, cursor, err := e.MonitorRevisions(ctx, after)
		if err != nil {
			return err
		}
		for _, revision := range revisions {
			summary, err := e.MonitorSummary(ctx, revision.RunID)
			if err != nil {
				return err
			}
			entries = append(entries, runListEntry{RunID: summary.ID, WorkflowID: summary.WorkflowID, Status: summary.Status, Outcome: summary.Outcome, Created: summary.Created, AwaitingHost: summary.AwaitingHosts > 0, Subject: summary.Subject})
		}
		if cursor == "" {
			break
		}
		after = cursor
	}
	created := func(entry runListEntry) time.Time {
		at, _ := time.Parse(time.RFC3339Nano, entry.Created)
		return at
	}
	slices.SortFunc(entries, func(a, b runListEntry) int {
		if order := created(b).Compare(created(a)); order != 0 {
			return order
		}
		return strings.Compare(a.RunID, b.RunID)
	})
	total := len(entries)
	if len(entries) > *limit {
		entries = entries[:*limit]
	}
	if c.format != "text" {
		return c.emit(map[string]any{"schema_version": runListVersion, "total": total, "runs": entries})
	}
	for _, entry := range entries {
		outcome := "—"
		if entry.Outcome != nil {
			outcome = *entry.Outcome
		}
		line := fmt.Sprintf("%s status=%s outcome=%s workflow=%s created=%s", entry.RunID, entry.Status, outcome, entry.WorkflowID, entry.Created)
		if entry.AwaitingHost {
			line += " awaiting_host: session task --run " + entry.RunID + " --all"
		}
		if _, err := fmt.Fprintln(c.out, line); err != nil {
			return err
		}
	}
	if total > len(entries) {
		_, err := fmt.Fprintf(c.out, "%d of %d shown; run list --limit %d shows all\n", len(entries), total, total)
		return err
	}
	return nil
}

func renderRun(w io.Writer, v prifly.RunView) error {
	outcome := "—"
	if v.Run.Outcome != nil {
		outcome = *v.Run.Outcome
	}
	if _, err := fmt.Fprintf(w, "Run %s\nstatus=%s outcome=%s version=%d cut=%d driver_live=%t\nprofile=%s trust=%s\n", strconv.Quote(v.Run.ID), v.Run.Status, outcome, v.RunVersion, v.Cut, v.DriverLive, v.Run.Profile, v.Run.TrustProfile); err != nil {
		return err
	}
	for _, stop := range v.Run.Stops {
		if stop.Status == "active" {
			if _, err := fmt.Fprintf(w, "active_stop=%s generation=%d kind=%s epoch=%d\n", strconv.Quote(stop.ID), stop.Generation, stop.Kind, v.Run.ControlEpoch); err != nil {
				return err
			}
		}
	}
	// The deadline was reachable only through --json, so a reader of the text
	// summary reported that the state named no deadline at all and worked from
	// that. Only the attempts still in force answer "how long does the work I am
	// doing now have"; settled ones are history and stay in --json.
	for _, id := range v.Run.Active {
		attempt := v.Run.Attempts[id]
		if attempt == nil || attempt.Deadline.UTC == "" {
			continue
		}
		if _, err := fmt.Fprintf(w, "attempt %s deadline=%s\n", strconv.Quote(id), attempt.Deadline.UTC); err != nil {
			return err
		}
	}
	// Two different things were one counter: a Run with sealed step outputs and
	// no finished stage read as if nothing had been captured at all.
	sealed := 0
	for _, attempt := range v.Run.Attempts {
		if attempt != nil && attempt.Accepted != nil {
			sealed += len(attempt.Accepted.Outputs)
		}
	}
	if _, err := fmt.Fprintf(w, "diagnostics=%d run_outputs=%d step_outputs=%d unresolved=%t\n", len(v.Run.Diagnostics), len(v.Run.Outputs), sealed, v.Run.HasUnresolvedEffects); err != nil {
		return err
	}
	// A counter is not a cause. When a run carries recorded failures, the
	// reader gets the code, the phase and the authority's own account of it.
	for _, d := range v.Run.Diagnostics {
		if d.Severity != "error" {
			continue
		}
		if _, err := fmt.Fprintf(w, "diagnostic %s phase=%s %s\n", strconv.Quote(d.Code), d.Phase, d.Message); err != nil {
			return err
		}
	}
	if v.Run.DecisionSheet != nil {
		if _, err := fmt.Fprintf(w, "decisions=%d pending_decision=%t\n", len(v.Run.DecisionLedger), v.Run.PendingDecision != nil); err != nil {
			return err
		}
	}
	// A worker reading this summary is usually asking one question: was my own
	// result accepted. Printing only counters sent it to the authority storage
	// for a verdict the view already holds.
	steps := make([]string, 0, len(v.Run.Steps))
	for id, step := range v.Run.Steps {
		if step != nil && step.Verdict != "" {
			steps = append(steps, id)
		}
	}
	slices.Sort(steps)
	for _, id := range steps {
		step := v.Run.Steps[id]
		if _, err := fmt.Fprintf(w, "step %s status=%s verdict=%s outputs=%d\n", strconv.Quote(id), step.Status, step.Verdict, len(step.Outputs)); err != nil {
			return err
		}
	}
	// What each step declared it may change, from its sealed definition. The
	// boundary of an external write was sealed and reachable only as raw
	// definition bytes: a pilot looking for it here found nothing.
	for _, effect := range v.StepEffects {
		line := fmt.Sprintf("effect stage=%s step=%s class=%s retry_class=%s", effect.StageID, strconv.Quote(effect.StepInstanceID), effect.Class, effect.RetryClass)
		if boundary := effect.ExternalWrite; boundary != nil {
			line += fmt.Sprintf(" system=%s operations=%s target=%s", strconv.Quote(boundary.System), strings.Join(boundary.Operations, ","), strconv.Quote(boundary.Target))
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	if err := renderQuestions(w, v.Run); err != nil {
		return err
	}
	return renderTiming(w, v.Timing, v.Cut)
}

// renderQuestions prints what each host said about the questions its step
// answered, in the order the attempts were admitted. They were reachable only
// as a field of the stored attempt, and the operator reading this summary is
// the one who has to see where the work was steered and on what basis.
func renderQuestions(w io.Writer, r prifly.Run) error {
	attempts := make([]*prifly.Attempt, 0, len(r.Attempts))
	for _, attempt := range r.Attempts {
		if attempt != nil && attempt.QuestionReport != nil {
			attempts = append(attempts, attempt)
		}
	}
	slices.SortFunc(attempts, func(a, b *prifly.Attempt) int {
		if order := strings.Compare(a.Admitted.UTC, b.Admitted.UTC); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	for _, attempt := range attempts {
		stage := ""
		if activation := r.Activations[attempt.ActivationID]; activation != nil {
			stage = activation.StageID
		}
		if len(attempt.QuestionReport.Questions) == 0 {
			if _, err := fmt.Fprintf(w, "questions stage=%s attempt=%s none (the host said the step met no question)\n", stage, strconv.Quote(attempt.ID)); err != nil {
				return err
			}
			continue
		}
		for _, q := range attempt.QuestionReport.Questions {
			line := fmt.Sprintf("question stage=%s attempt=%s basis=%s", stage, strconv.Quote(attempt.ID), q.Basis)
			if q.DecisionID != "" {
				line += " decision=" + q.DecisionID
			}
			if q.Port != "" {
				line += " input=" + q.Port
			}
			line += " question=" + strconv.Quote(q.Question) + " answer=" + strconv.Quote(q.Answer)
			if _, err := fmt.Fprintln(w, line); err != nil {
				return err
			}
		}
	}
	return nil
}

func decisionProfile(sheet *prifly.DecisionSheet) string {
	if sheet == nil {
		return ""
	}
	return sheet.PackageProfile
}

// timingValue leads with the value that covers the whole span and names the
// clock it came from. A known part is the prefix one clock session could
// measure, not the time the node took: printed bare it reported 0 ms for
// seventeen minutes of work.
func timingValue(duration prifly.Duration) string {
	switch {
	case duration.ValueMS != nil:
		return strconv.FormatInt(*duration.ValueMS, 10) + "ms measured"
	case duration.EstimateMS != nil:
		return "~" + strconv.FormatInt(*duration.EstimateMS, 10) + "ms by wall clock"
	case duration.KnownMS != nil:
		return "at least " + strconv.FormatInt(*duration.KnownMS, 10) + "ms measured"
	}
	return "unknown"
}

// timeSummary is the one line an operator reads for where the time went.
// Empty for a Run whose calculator publishes none of these.
func timeSummary(root prifly.TimingNode) string {
	parts := []string{}
	for _, metric := range []struct{ name, label string }{
		{"elapsed", "elapsed"}, {"host_work_sum", "host_work"}, {"host_pickup_sum", "waiting_for_host"},
		{"decision_wait_sum", "waiting_for_answer"}, {"executor_sum", "programs"}, {"check_executor_sum", "checks"}, {"idle", "nothing_running"},
	} {
		d, ok := root.Metrics[metric.name]
		if !ok || d.Quality == "not_applicable" {
			continue
		}
		parts = append(parts, metric.label+"="+strconv.Quote(timingValue(d)))
	}
	if _, ok := root.Metrics["idle"]; !ok {
		return ""
	}
	return "time " + strings.Join(parts, " ")
}

func renderTiming(w io.Writer, t prifly.TimingTree, cut int64) error {
	if _, err := fmt.Fprintf(w, "Timing %s cut=%d as_of=%s\n", t.CalculatorRevision, cut, t.AsOf.UTC); err != nil {
		return err
	}
	// Where the Run's time went, as sums over its attempts: from revision 4 the
	// time with a host, the waits inside it and the time nothing ran are
	// numbers of their own. Sums, not a partition: parallel work overlaps.
	if line := timeSummary(t.Root); line != "" {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	var visit func(prifly.TimingNode, int) error
	visit = func(n prifly.TimingNode, depth int) error {
		duration := n.Metrics["elapsed"]
		value := timingValue(duration)
		if _, err := fmt.Fprintf(w, "%s%s %s status=%s elapsed=%s quality=%s\n", strings.Repeat("  ", depth), n.Kind, strconv.Quote(n.ID), n.Status, value, duration.Quality); err != nil {
			return err
		}
		for _, child := range n.Children {
			if err := visit(child, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	return visit(t.Root, 0)
}
func writeCSV(w io.Writer, value any) error {
	// Export the exact structured report as escaped JSON cells, not an Excel
	// formula. No numeric value/coverage is silently changed into a display zero.
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(b, &object); err != nil {
		return usageError("CSV requires a structured report")
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	writer := csv.NewWriter(w)
	if err := writer.Write([]string{"field", "json_value"}); err != nil {
		return err
	}
	for _, key := range keys {
		if err := writer.Write([]string{csvSafe(key), csvSafe(string(object[key]))}); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}
func csvSafe(s string) string {
	trim := strings.TrimLeft(s, " \t\r\n")
	if len(trim) > 0 && strings.ContainsRune("=+-@", rune(trim[0])) || strings.HasPrefix(s, "\t") || strings.HasPrefix(s, "\r") || strings.HasPrefix(s, "\n") {
		return "'" + s
	}
	return s
}

const help = `Pri-Fly — deterministic local workflow runner

Global: --project DIR  --json  --format text|json|csv

  update                           Install the newest signed stable release for this managed binary
  init [--profile PROFILE] [DIR]    Empty installation; default foundation-sequence/1
  reset --full-force [--scan-root DIR]... [--confirm DIGEST] | reset --full-force --resume ID [--confirm DIGEST]
                                   Preview or confirm deletion of current-user Pri-Fly data and owned worktrees; preserves source repositories and Git refs
  project init [--repository DIR] [--state-root DIR] [--host codex-cli|codex-app|claude-code]
                                   Create a tracked .prifly project profile and separate local authority state
  project workflows [--repository DIR]
                                   List the project scenarios that the launcher may start and their declared inputs
  project workflows search [QUERY] [--category ID] [--catalog URL]
                                   Read a workflow catalog; discovery only, nothing is copied into the project
  project workflows add SOURCE [--ref REF] [--path DIR] [--name NAME] [--catalog URL] [--repository DIR]
                                   Copy one workflow folder from a Git repository or catalog entry into .prifly/workflows and declare it; nothing is sealed, trusted or executed
  project workflows update NAME [--ref REF] [--repository DIR]
                                   Refresh an installed folder to its tracked ref; local edits are refused, extend.yaml and the team's project/ subtree are kept
  project workflows remove NAME [--repository DIR]
                                   Delete the folder and its launches from the tracked profile; authority packages and Runs stay
  project questionnaire --repository DIR (--package NAME|--launch ID)
                [--package-profile NAME] [--decision-policy attended|autonomous] [--preflight-answer ID=JSON] [--runtime-answer ID=JSON]
                                   An unnamed profile, policy or answer is the project's standing one from extend.yaml (profile:, answers:), then the package's
                [--expected-decision-catalog-digest DIGEST]
                                   Read applicable/conditional decisions and optional typed preanswers without creating a Run
  project questionnaire --prepare --launch ID [the same arguments as project start]
                                   Profile /3: validate and show the exact launch summary read-only; pass its review_digest to start
  project schema-migration inspect --repository DIR --launch ID [--host HOST] [--package-profile NAME] [--id ID]
  project schema-migration set --repository DIR --launch ID --host HOST --id ID --expected-build-key KEY --expected-generation N --reason TEXT [--command-id ID]
  project schema-migration clear --repository DIR --launch ID --expected-generation N --reason TEXT [--command-id ID]
                                   Save an existing owner decision for one exact launch build; inspect never writes, explicit --schema-migration overrides once
  project runners update [--repository DIR]
                                   Replace only exact known generated host runners; customized files are refused,
                                   a declared host without a runner in this clone is listed as missing_hosts
  project runners add --host codex-cli|codex-app|claude-code [--repository DIR]
                                   Attach selected hosts explicitly; repeat --host to add more than one
  project local set [--executable PATH] [--allow-executable NAME=PATH] [--env NAME=VALUE] [--repository DIR]
                                   Set machine-only local.yaml paths and the environment its programs run with; the authority and shared workflow stay unchanged
  project extend --workflow FILE --workflow-id ID --extensions FILE --output FILE [--step-ref NAME=JSON] [--step-source NAME=FILE]
                                   Insert declared steps into one exact compiled workflow; nothing is sealed, imported or run
                                   --step-ref and --step-source are one pair per step: the ref is written into the workflow, the source is the file it is checked against
                                   NAME is the short step: name from extend.yaml, not the id: inside the file; the known-step list is built from --step-ref alone
                                   examples/troubleshooting.md of the Pri-Fly repository has the worked pair and the refusal each half produces alone
  project compile --repository DIR --package NAME [--host codex-cli|codex-app|claude-code] --output DIR [--value NAME=JSON] [--strict-child-outcome-routes]
                                   Seal one declared YAML package; import remains a separate owner decision
  project epic open --file PLAN.json --command-id ID [--repository DIR]
  project epic show --run RUN_ID [--repository DIR]
  project epic chat-name --epic-id ID [--epic-number NUMBER] [--run-name NAME] [--repository DIR]
  project epic set-parallelism --run RUN_ID --parallelism N --expected-version VERSION --command-id ID [--repository DIR]
  project epic command --file COMMAND.json [--repository DIR]
  project epic answer --file ANSWER.json [--repository DIR]
  project epic host --run RUN_ID [--watch] [--adapter ABSOLUTE_PATH --allow-execution] [--repository DIR]
                                   Observe an epic and resume eligible existing Runs; an approved adapter handles chats
  project start --repository DIR --launch ID [--host codex-cli|codex-app|claude-code] [--brief FILE] [--input PORT=FILE] [--input-ref PORT=REF.json] [--workspace worktree|checkout]
                [--run-name NAME] [--epic-id ID [--epic-number NUMBER]] [--strict-child-outcome-routes]
                [--package-profile NAME] [--preflight-answer ID=JSON] [--decision-policy attended|autonomous] [--expected-decision-catalog-digest DIGEST]
                [--runtime-answer ID=JSON] [--allow-execution] [--expected-launch-digest DIGEST]
                                   A runtime answer is sealed before the Run starts: the step that raises that decision gets this value and does not wait
                                   Show a pre-dispatch summary on stderr, then seal and drive; stdout keeps one final result
                                   A refusal certain before the summary (such as dependency_limit) comes alone, with no summary; one met
                                   only after it (the machine's configuration changed meanwhile) is the last document of stderr, exit non-zero
                                   Profile /3 needs host/Git/brief only when declared; Git writes require a workspace: --workspace, else the launch's standing workspace: in project.yaml
                                   A launch's preflight: program in project.yaml runs in the repository before anything is taken; a non-zero exit refuses the launch with its output
                                   Answer the declared questions up front with repeated --preflight-answer; project questionnaire lists them and returns the digest
                                   Profile /3: get --expected-launch-digest from project questionnaire --prepare with the same start arguments
                                   Epic launch: pass --epic-run RUN_ID --epic-task TASK --epic-chat CHAT --host HOST to prepare and start
                                   Reviewed epic start requires --command-id ID and accepts --workspace-commit COMMIT for a worktree
                                   A package profile is chosen once: with --package-profile, do not also answer the decision that selects it
  project continue --repository DIR --launch ID --source-run RUN_ID --prepare [--host HOST] [--workspace worktree|checkout] [--workspace-commit COMMIT] [--from-stage STAGE] [--allow-duplicate-continuation]
  project continue --repository DIR --launch ID --source-run RUN_ID --expected-launch-digest DIGEST [the same reviewed options]
                                   Start a Run of a workflow that declares a continuation from a finished Run: it takes the inputs the workflow names and the source Run's tree as left; COMMIT claims a new tree there instead
                                   With a launch of the source Run's own workflow, resume it where it stopped, if that workflow declares resumable: accepted stages before that point are carried, the rest runs again with the source's inputs in its tree; STAGE starts from an earlier accepted stage; with no answer, profile or policy named, the source Run's sealed answers are taken
                                   An active continuation or resume of the same source refuses another launch unless --allow-duplicate-continuation is reviewed on prepare and start
  project recover --repository DIR --launch ID --source-run RUN_ID --host HOST --prepare [--from-stage STAGE]
  project recover --repository DIR --launch ID --source-run RUN_ID --host HOST --expected-launch-digest DIGEST --allow-execution [--from-stage STAGE]
                                   Resume a technically failed Run at its failed stage, or STAGE before it, on a new package, in the source Run's own tree with its sealed answers unless others are named; prepare is read-only
  capabilities                     Implemented contracts/profiles, not permission grants
  exit-codes                       What every exit status of this tool means, for a driver that reads $?
   0 the command was carried out. Waiting is reported this way too: run drive returns 0 while an
     assisted attempt is outstanding, so read status/outcome/verdict for the workflow's own result
   2 refused with no narrower class: the form, the input, an object that does not exist, or a
     refusal this build does not sort further
   3 refused by the authority's state or object policy: the version, epoch, claim, slot, admission
     or access this command assumed is not the one held
   4 refused as forbidden: the authority is read-only, or this principal or file may not do it
   5 refused because it cannot be done now: unsupported by this build, an exhausted allowance, or
     a bound that was not met in time
   6 the authority needs attention before more work: recovery, integrity, storage version, persistence
   7 interrupted: the client was stopped; inspect the recorded run before any retry
   Every nonzero status is a refusal and ends stderr with one Problem envelope whose code names the
   exact reason; a command that already wrote a pre-dispatch document to stderr leaves it in front,
   so read the last document of stderr, not the whole stream. No nonzero status means a healthy
   wait; 5 in particular is a refusal, not a handoff
   That code is greppable: examples/troubleshooting.md of the Pri-Fly repository indexes the ones
     teams actually hit by symptom, and names the field or flag that answers each
  version | doctor [--claim ID | --storage] | inventory     Versions, integrity, claim ownership, definitions
  ref FILE --id ID --version X.Y.Z [--raw-text]
                                   Canonical JSON/YAML; --raw-text hashes exact UTF-8 resource bytes
  schema [NAME] [--def DEFINITION]
                                   One exact wire contract or authoring document, or the list of names when NAME is omitted
                                   --def returns one definition with the closure it references, instead of the whole bundle
                                   Authoring YAML has worked references in examples/authoring/ of the Pri-Fly repository;
                                   extension-authoring-reference.yaml shows a complete extend.yaml, extensions included
  validate --workflow FILE          Shape, refs, graph and profile validation; FILE is resolved from the authority root, not the working directory
  preview --workflow FILE [--brief FILE] [--input-ref PORT=REF.json]
  run start --workflow FILE --brief FILE [--input PORT=FILE] [--input-ref PORT=REF.json] [--drive] [--grant ID] [--schema-migration ID]

  run fork --file REQUEST.json      Create a linked Run from exact sealed refs; old Run is unchanged
  run list [--limit N]              This authority's Runs, newest first: id, workflow, status, outcome, created,
                                   and whether a task waits for its host; --json answers run-list/1. Reads only
  run status|next|explain|events|timing RUN_ID
  run output RUN_ID --attempt ID    The newest 64 KiB of stdout and stderr of a program whose executor declares
                                   live_output; offsets name what was skipped. Nothing for any other program.
  run progress RUN_ID               What each program step said about its own progress over fd 4: phase, count,
                                   when, and whether that is now (reported), old (stale), absent (not_reported)
                                   or unknowable here (unavailable). A diagnostic, never the step's result.
                                   events reads one bounded page: --limit N (1..1000) and --after SEQ continue it,
                                   and a partial answer names the next value in next_after, so a reader never
                                   has to open the authority's own storage to finish reading a Run's history.
                                   With --json the events are in .view.events, not .events: jq '.view.events[]'
                                   status names what each step declared it may change: its effects class,
                                   retry_class and, for external_write, the system, operations and target;
                                   question lines say which questions each assisted step answered, the answer and
                                   its basis, as the host reported them (.run.attempts[].question_report in --json)
                                   next answers the move this Run has now. awaiting_host: a task handed to a host waits
                                   for you, and next_command names the command that takes it; idle: nobody waits
                                   explain on a finished Run names where its graph stopped in finish: the invocation,
                                   the finish stage, the outcome, and the stage and verdict of the edge that reached it
                                   when the sealed plan names exactly one, so the reason for an outcome is read here
                                   rather than from activations and the workflow source
                                   timing node kinds: run, workflow_invocation, stage_activation, step_instance, attempt, check_execution
                                   A node's metrics carry only numbers; the boundaries they were measured between are the same-named entry of its intervals, as from_ref/to_ref
                                   kind inside from_ref/to_ref names what a boundary was read from and is a separate vocabulary from a node's kind: it also uses step, activation, invocation, stop and report
  run drive RUN_ID [--next] [--stop-before-program]
                                   Foreground owner; interrupt requests cancel. --next answers with the next action instead of the run view
                                   A program step runs to completion inside this call: a host with a client timeout drives such a Run in the background
                                   --stop-before-program drives through control stages and handoffs and hands control back before admitting one, so the host chooses how to run it
  run decisions RUN_ID              Read the sealed decision ledger and pending question
  run decision RUN_ID request --attempt ID --envelope-digest DIGEST --decision ID --expected-run-version N [--yield-execution]
                                   Compatible executor requests one declared runtime decision
  run decision RUN_ID answer --decision ID --request-digest DIGEST --expected-run-version N --value JSON
                                   Answer exactly the current pending decision; --request-digest is pending_request_digest from run decisions, not the request_digest of a command receipt
  run pause|cancel|stop RUN_ID --reason TEXT [--command-id ID]
                                   stop reads the restriction from --kind pause|cancel; pause and cancel state it in the operation
  run release RUN_ID --expected-epoch N --stop ID:GENERATION --reason TEXT
  run resume RUN_ID --expected-version N --reason TEXT
  run reopen RUN_ID --expected-version N --reason TEXT
                                   Run again the stage a technically failed Run broke on; completed stages keep their sealed outputs and are not re-run. Refused for a Run that reached an outcome: an accepted fail is an answer, not a breakage
  run resolve RUN_ID (--attempt ID | --check ID) --outcome not_applied|applied --reason TEXT [--expected-version N] [--test-report FILE]
                                   Close one obligation whose outcome the authority never observed, by owner attestation; it frees the slot and never re-runs anything. A program declaring external_write lands here when it ends without an accepted result unless its retry_class is idempotent (failure code external_write_unreconciled); after it, project continue runs the step again
  run waive RUN_ID --step STEP --check-id ID --check-version X.Y.Z --check-digest DIGEST --reason TEXT
  run waivers RUN_ID                A waiver is not a pass: the outcome stays completed_with_waivers
  control status                    Enrolled session principal, object access and control stops
  control stop --scope installation|project --reason TEXT [--command-id ID]
  control release --scope installation|project --expected-epoch N --stop ID:GENERATION --reason TEXT
                                   Authority-side stops; they forbid new admissions, not running work
  package import --dir DIR --reason TEXT [--command-id ID]
                                   Seal, verify and trust a local package; nothing in it is executed
  package schema-migration prepare --request FILE
                                   Read-only exact consumer/schema/supplier review; incomplete choices are diagnostic
  package schema-migration apply --plan FILE --expected-review-digest DIGEST --reason TEXT [--command-id ID]
                                   Owner-scoped exception for verified shared schemas; preserves terminal revoke and old Runs
  package schema-migration inspect --id ID
                                   Recorded decision and its current validity; later lifecycle decisions invalidate it
  package list                      Trusted packages, their origin and recorded trust decision
                                   author_package names the edition an author wrote; it is shown, never accepted by --package, since two builds of it are one version
  package inspect --ref REF.json | --component ID [--package ID@VERSION]
                                   Read one exact sealed package, or the bytes of one component it declares, by the ID the package gave it
                                   A JSON component comes back in component; a context is prose and comes back in component_text
                                   Several trusted packages can declare one component; --package names which edition to read
  package import --archive FILE.tar [--signature FILE.sig] --reason TEXT
  package trust-root --id ID --public-key HEX --reason TEXT | --id ID --remove --reason TEXT
                                   A key inside a package never appoints itself trusted
  package verify --id ID --version X.Y.Z
                                   Re-read every sealed byte; a mismatch is reported, never repaired
  package remove|quarantine|revoke|restore --id ID --version X.Y.Z --reason TEXT
                                   Remove refuses while a run holds it; revoke also blocks old pins
                                   Remove deletes nothing: it withdraws trust, frees the edition's registry entries,
                                   and restore with the same --id and --version undoes it
                                   Remove is the only status that releases this package's inventory pins, and revoke is terminal:
                                   a revoked revision is neither removed nor restored afterwards, so revoking forfeits that release
  claim create --repository DIR --owner ID [--base REF]
  claim create-set --repository DIR --repository DIR --owner ID
                                   One decision for the whole set: all resources or none
  claim list | claim heartbeat --id CLAIM --generation N | claim release --id CLAIM --generation N
                                   An expired lease blocks a conflicting claim; it never hands ownership over
  session task --run RUN_ID [--all] The sealed handoff an assisted host currently holds; --all lists every outstanding one
                                   Each handed-over task is also written to task.json in its attempt workspace, so the host needs only that directory
  session attach --file COMMAND.json
  session publish --file COMMAND.json
                                   Publish a sealed artifact before the assisted attempt settles
  action propose --file COMMAND.json
                                   Seal one exact ActionIntent proposal; this never executes it
  action admit --file COMMAND.json
                                   Consume exact approvals and retain ActionAdmission; this never delivers it
  session action --file COMMAND.json
                                   Backward-compatible alias for action propose
  session take --run RUN_ID --attempt ATTEMPT_ID [--host HOST]
                                   Record that you took this task, once, when you start it (the task's take_command).
                                   Reading a task writes nothing, so without it the monitor cannot tell the time the
                                   task waited for you from your own working time. A second take changes nothing
  session submit --file SUBMISSION.json
                                   Report for exactly the attempt and envelope that were handed over
                                   When the task says question_report: required, the report carries answered_questions:
                                   every question the step met -- a skill's own chat questions included -- with the answer
                                   and its basis (decision + decision_id, input + port, instructions, person, judgement);
                                   [] when there was none. Without it the report is refused as answered_questions_missing
  session submit --template --run RUN_ID [--attempt ATTEMPT_ID]
                                   The skeleton of that report: identities and admitted output slots filled, verdict, summary, digests and answered_questions left to the host
  session disconnect --run RUN_ID --attempt ATTEMPT_ID
                                   Record an expired handoff as unknown; it never becomes success
  approval policy --operation OP --quorum N --independence RULE --reason TEXT
  approval request --operation OP --intent-digest DIGEST --reason TEXT
  approval decide --id APPROVAL --decision approve|reject --reason TEXT
  approval revoke --id APPROVAL --reason TEXT | approval list
                                   One owner cannot form an independent quorum; such a decision is refused
  grant issue --subject ID --capability OP [--resource RESOURCE.json] --max-operations N --lifetime-ms MS --reason TEXT
  grant revoke --id GRANT --reason TEXT | grant list
                                   Bounded delegation; issuing it is gated exactly like what it delegates
  monitor [--addr 127.0.0.1:7777] [--scan-root DIRS]   registered authorities; --scan-root also walks DIRS
    --ui light --full-monitor-url URL [--base-path /light/] [--light-projection FILE]  read-only task board
                                   Local user Runs, disk usage and confirmed cleanup; DIRS is an OS path-list. Auto-starts on Run creation, without opening a browser.
  storage runs preview
  storage runs retire --expected-review-digest DIGEST
                                   Review and retire only eligible Runs from the prestable generation
  storage budget show
  storage budget set --bytes N --reason TEXT --prepare
  storage budget set --bytes N --reason TEXT --expected-review-digest DIGEST --command ID
                                   Raise the finite logical-page ceiling; review first, drive the existing Run separately
  capacity show | capacity set --capacity N --reason TEXT
                                   How many attempts run at once here; a workflow declares its own and the smaller governs
  command receipt --id COMMAND_ID   Inspect a lost response without re-running
  artifact attachments --run RUN_ID
  artifact import --file FILE [--type json|blob] [--schema-ref REF.json]
  artifact inspect --ref REF.json
  artifact export --ref REF.json --output FILE
  source import --file FILE --type json|blob [--schema-ref REF.json] [--media-type MIME]
    [--external-identity TEXT] [--external-version TEXT] [--external-scope TEXT]
                                   Returns a SourceSnapshot artifact; external metadata is unverified
  task prepare --input TASK.json  Validates TaskInput/1, seals it as a SourceSnapshot and writes a RunBrief
  step attach --file COMMAND.json
  step publish --file COMMAND.json | step status   (inside an admitted step)
  telemetry catalog | telemetry query --file QUERY.json

Release and resume are separate; neither silently starts a background driver.
Use --command-id to retry the same command. Exit 0 confirms a command/read,
not a successful workflow outcome. Read the typed status/outcome/verdict.
Local executables are trusted and run with your OS rights; this is not a sandbox.
A program runs in its own process group. Stopping it (timeout, cancel, a lost
driver) sends SIGTERM to the whole group, then SIGKILL to the group after its
grace_ms (at most 5000); the attempt ends only when the group is empty. Cleanup
the program starts is killed with it, so a program that needs longer finishes
its cleanup on its next run rather than moving it out of the group.
A step's effects.class external_write and its external_write boundary are its
author's statement in the Run's record, not a limit on what a program does.
Its retry_class decides what an interrupted program does: idempotent (running it
again ensures the state by itself, which nothing checks) is run again by project
continue; deduplicated, reconcile_required and never leave the Run uncertain
until run resolve. pure is refused: it means a step without effects.
Opt in with init --profile core-workflow/1 for on_error, JSON projections,
declared input defaults, choices, calls and bounded repeat.
Full context and automatic checks require core-configuration/2 and
core:adapter/local-process@2.0.0; automatic check executors use operation check.
Existing Runs retain their pinned semantics.
Not yet supported: external effect delivery/execution (ActionDelivery),
unattended execution, automatic retry/reconcile/compensation, generic external
subscriptions, backpressure/retention/GC, provider usage, comparisons and profiling.
`
