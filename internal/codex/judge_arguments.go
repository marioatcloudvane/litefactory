package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cloudvane/litefactory/internal/agent"
	"github.com/cloudvane/litefactory/internal/providerprocess"
	native "github.com/cloudvane/litefactory/pkg/execution/providers/codex"
)

// judgeBaseInstructions replaces the client's own base instructions. It is
// empty on purpose: the judge's behaviour is its role Markdown, delivered in
// the prompt, and the catalogue only removes the client's native persona.
const judgeBaseInstructions = ""

// writeJudgeCatalog defines tool metadata, never a different inference model.
// Its only slug is the exact resolved request; no ambient cache or provider
// catalogue can restore apply_patch or inject model-owned experimental tools.
func writeJudgeCatalog(path string, request agent.JudgeRequest, bundled map[string]any) error {
	levels := []map[string]string{}
	if request.Thinking != "" {
		levels = append(levels, map[string]string{"effort": string(request.Thinking), "description": "Factory-validated requested effort"})
	}
	model := map[string]any{
		"slug": request.Invocation.Model, "display_name": request.Invocation.Model,
		"description": "Factory read-only judge", "supported_reasoning_levels": levels,
		"shell_type": "unified_exec", "visibility": "list", "supported_in_api": true,
		"priority": 0, "availability_nux": nil, "upgrade": nil,
		"base_instructions":                 judgeBaseInstructions,
		"model_messages":                    map[string]any{"persistent_instructions": "", "instructions_template": judgeBaseInstructions},
		"include_skills_usage_instructions": false, "include_plugin_usage_instructions": false,
		"include_apps_usage_instructions": false, "support_verbosity": false,
		"apply_patch_tool_type": nil, "experimental_supported_tools": []string{},
		"truncation_policy": map[string]any{"mode": "tokens", "limit": 10000},
		"input_modalities":  []string{"text"}, "supports_search_tool": false,
		"supports_experimental_context": false, "node_repl_disabled": true,
		"tool_mode": "direct", "multi_agent_version": nil,
	}

	if bundled != nil {
		// Keep protocol, context limits, native defaults and the native shell
		// type (the read-only sandbox confines it), but overwrite every other
		// model-owned tool capability and instruction with the factory ceiling.
		native := bundled
		for _, key := range []string{"slug", "display_name", "description", "base_instructions", "model_messages", "include_skills_usage_instructions", "include_plugin_usage_instructions", "include_apps_usage_instructions", "apply_patch_tool_type", "experimental_supported_tools", "input_modalities", "supports_search_tool", "supports_experimental_context", "node_repl_disabled", "tool_mode", "multi_agent_version"} {
			native[key] = model[key]
		}
		model = native
	}
	if request.Thinking != "" {
		model["default_reasoning_level"] = string(request.Thinking)
	}
	data, err := json.Marshal(map[string]any{"models": []any{model}})
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

func (r *Runner) judgeArguments(request agent.JudgeRequest, catalogPath string) ([]string, error) {
	if err := request.Validate(); err != nil {
		return nil, err
	}
	overrides, err := r.mcpOverrides(request.Invocation.MCPLaunch, true)
	if err != nil {
		return nil, err
	}
	filesystem, err := judgeFilesystem(request, r.paths.Home())
	if err != nil {
		return nil, err
	}
	settings := []string{
		// The judge's shell runs under a factory permissions profile, not the
		// read-everything read-only sandbox: system files needed to run
		// commands, plus only the checkout and the context directories.
		`default_permissions="` + judgePermissionProfile + `"`,
		"permissions." + judgePermissionProfile + ".filesystem=" + filesystem,
		"permissions." + judgePermissionProfile + ".network.enabled=false",
		"model_catalog_json=" + mcpQuote(catalogPath),
		`approval_policy="never"`, `web_search="disabled"`, `mcp_servers={}`,
		`project_doc_max_bytes=0`, `project_doc_fallback_filenames=[]`,
		`hooks={}`, `plugins={}`, `skills.config=[]`,
		`tools.update_plan.enabled=false`, `tools.experimental_request_user_input.enabled=false`,
		`check_for_update_on_startup=false`, `features.skip_host_skill_discovery=true`,
	}
	// The shell stays on so the judge can read files; the permissions profile
	// confines reads to the two roots and forbids writes and network. Every
	// other native tool is off.
	features := []string{
		"view_image", "image_generation", "multi_agent", "multi_agent_v2",
		"apps", "plugins", "browser_use", "browser_use_external", "browser_use_full_cdp_access", "computer_use",
		"code_mode", "code_mode_host", "in_app_browser", "enable_mcp_apps", "auth_elicitation",
		"request_permissions_tool", "token_budget", "current_time_reminder", "sleep_tool", "send_message_to_user_async",
		"deferred_executor", "tool_suggest", "standalone_web_search", "js_repl", "hooks", "skill_search", "skill_mcp_dependency_install", "shell_snapshot",
	}
	return native.ScopedArguments(native.ScopedOptions{Model: request.Invocation.Model, Configurations: settings, DisabledFeatures: features, Effort: string(request.Thinking), ReasoningSummary: r.reasoningSummary(), ExtraArgs: overrides}), nil
}

// judgePermissionProfile names the factory's read-confined shell profile.
const judgePermissionProfile = "factory_judge"

// judgeTempRoots includes lexical platform aliases as well as the canonical
// temp location. The same set is validated and rendered; no rule precedence is
// needed to make evidence readable.
func judgeTempRoots() []string {
	roots := []string{"/private/tmp", "/private/var/tmp", "/tmp", "/var/tmp", filepath.Clean(os.TempDir())}
	for _, root := range slices.Clone(roots) {
		if resolved, err := canonicalJudgePath(root); err == nil {
			roots = append(roots, resolved)
		}
	}
	return uniqueJudgePaths(roots)
}

// canonicalJudgePath resolves existing ancestors too, so a not-yet-created
// workspace cannot hide an unsafe placement behind a symlink.
func canonicalJudgePath(path string) (string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "\x00\r\n") {
		return "", fmt.Errorf("%w: judge path is not absolute and clean", agent.ErrInvalidRequest)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return filepath.Clean(resolved), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	// A dangling link is not a missing path: resolving only its parent
	// would conceal the eventual target when it later appears.
	if info, statErr := os.Lstat(path); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: judge path has an unresolved symlink", agent.ErrInvalidRequest)
	}
	parent := filepath.Dir(path)
	if parent == path {
		return "", err
	}
	resolved, err = canonicalJudgePath(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolved, filepath.Base(path)), nil
}

func uniqueJudgePaths(paths []string) []string {
	slices.Sort(paths)
	return slices.Compact(paths)
}

func judgePathContains(parent, child string) bool {
	relative, err := filepath.Rel(parent, child)
	if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return true
	}
	// EvalSymlinks preserves lexical case on case-insensitive filesystems.
	// Compare existing ancestor identities while preserving missing suffixes.
	// For a missing protected suffix, compare component case conservatively:
	// rejecting an ambiguous spelling is safer than reopening private state
	// when that directory is subsequently created.
	parentBase := parent
	var parentTail []string
	var parentInfo os.FileInfo
	for {
		parentInfo, err = os.Stat(parentBase)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(parentBase) == parentBase {
			return false
		}
		parentTail = append(parentTail, filepath.Base(parentBase))
		parentBase = filepath.Dir(parentBase)
	}
	var childTail []string
	for current := child; ; current = filepath.Dir(current) {
		if childInfo, err := os.Stat(current); err == nil && os.SameFile(parentInfo, childInfo) {
			if len(parentTail) > len(childTail) {
				return false
			}
			for i := range parentTail {
				if !strings.EqualFold(parentTail[len(parentTail)-1-i], childTail[len(childTail)-1-i]) {
					return false
				}
			}
			return true
		}
		if filepath.Dir(current) == current {
			return false
		}
		childTail = append(childTail, filepath.Base(current))
	}
}

func judgePathsOverlap(a, b string) bool { return judgePathContains(a, b) || judgePathContains(b, a) }

func judgeDenyRoots(factoryHomes ...string) ([]string, error) {
	roots := judgeTempRoots()
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	for _, name := range []string{".ssh", ".aws", ".azure", ".gnupg", ".kube", ".config", ".codex", ".litefactory"} {
		roots = append(roots, filepath.Join(home, name))
	}
	for _, home := range factoryHomes {
		if home != "" && home != "." {
			roots = append(roots, home)
		}
	}
	for _, root := range slices.Clone(roots) {
		canonical, err := canonicalJudgePath(root)
		if err != nil {
			return nil, fmt.Errorf("judge deny root: %w", err)
		}
		roots = append(roots, canonical)
	}
	return uniqueJudgePaths(roots), nil
}

// ValidateAdvisoryWorkspace rejects unsafe placement before allocation. The
// parent must be private feature scratch space, outside factory state, temp,
// private homes and shared system runtime locations.
func ValidateAdvisoryWorkspace(factoryHome, parent string) error {
	canonicalHome, err := canonicalJudgePath(factoryHome)
	if err != nil {
		return fmt.Errorf("unsafe advisory factory home: %w", err)
	}
	canonicalParent, err := canonicalJudgePath(parent)
	if err != nil {
		return fmt.Errorf("unsafe advisory workspace: %w", err)
	}
	denied, err := judgeDenyRoots(canonicalHome)
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	canonicalUserHome, err := canonicalJudgePath(home)
	if err != nil {
		return err
	}
	if canonicalParent == canonicalUserHome {
		return fmt.Errorf("unsafe advisory workspace: user home is shared")
	}
	for _, root := range append(denied, "/", "/bin", "/sbin", "/usr", "/lib", "/lib64", "/etc", "/dev", "/proc", "/sys", "/run", "/var", "/private/var", "/private/etc", "/System", "/Library") {
		// Filesystem root is forbidden as a grant itself, rather than as an
		// ancestor of every possible workspace.
		if root == "/" {
			if canonicalParent == root {
				return fmt.Errorf("unsafe advisory workspace: filesystem root")
			}
			continue
		}
		resolved, err := canonicalJudgePath(root)
		if err != nil {
			return err
		}
		if judgePathsOverlap(canonicalParent, resolved) {
			return fmt.Errorf("unsafe advisory workspace %q overlaps protected root %q", canonicalParent, resolved)
		}
	}
	return nil
}

// judgeFilesystem renders narrow canonical read grants and the same deny set
// used to validate them. Nothing is writable. Overlapping reads fail before
// the provider is launched, regardless of the client's precedence rules.
func judgeFilesystem(request agent.JudgeRequest, factoryHomes ...string) (string, error) {
	denied, err := judgeDenyRoots(factoryHomes...)
	if err != nil {
		return "", err
	}
	entries := []string{mcpQuote(":minimal") + `="read"`}
	for _, root := range denied {
		entries = append(entries, mcpQuote(root)+`="deny"`)
	}
	for _, dir := range append([]string{request.Invocation.WorkingDirectory}, request.Invocation.ReadableDirectories...) {
		canonical, err := canonicalJudgePath(dir)
		if err != nil {
			return "", err
		}
		if canonical == "/" {
			return "", fmt.Errorf("%w: judge read root is filesystem root", agent.ErrInvalidRequest)
		}
		for _, root := range denied {
			if judgePathsOverlap(canonical, root) {
				return "", fmt.Errorf("%w: judge read root %q overlaps denied root %q", agent.ErrInvalidRequest, canonical, root)
			}
		}
		entries = append(entries, mcpQuote(canonical)+`="read"`)
	}
	return "{" + strings.Join(entries, ",") + "}", nil
}

// judgeBundledModel reads the installed client's own offline catalogue without
// authentication or a model turn. Unknown literal IDs retain native fallback
// behavior rather than silently selecting another model.
func (r *Runner) judgeBundledModel(ctx context.Context, request agent.JudgeRequest, env []string) (map[string]any, error) {
	probe := request
	probe.Invocation.Prompt = "Read only the installed bundled model catalogue."
	var output bytes.Buffer
	oversized := false
	err := providerprocess.RunJudgeProcess(ctx, r.binary.Path, []string{"debug", "models", "--bundled"}, env, probe, 10*time.Second, func(line []byte) {
		if output.Len()+len(line) > 1<<20 {
			oversized = true
			return
		}
		_, _ = output.Write(line)
	}, func(string, int, int) { oversized = true })
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || oversized {
		return nil, errors.Join(agent.ErrJudgeIsolationUnverified, errors.New("judge client bundled catalogue could not be read"))
	}
	var catalog struct {
		Models []map[string]any `json:"models"`
	}
	if json.Unmarshal(output.Bytes(), &catalog) != nil || catalog.Models == nil {
		return nil, errors.Join(agent.ErrJudgeIsolationUnverified, errors.New("judge client bundled catalogue is invalid"))
	}
	var matched map[string]any
	for _, model := range catalog.Models {
		if slug, ok := model["slug"].(string); ok && slug == request.Invocation.Model {
			if matched != nil {
				return nil, agent.ErrJudgeIsolationUnverified
			}
			matched = model
		}
	}

	if request.Thinking != "" {
		supported := false
		if matched != nil {
			if levels, ok := matched["supported_reasoning_levels"].([]any); ok {
				for _, level := range levels {
					if entry, ok := level.(map[string]any); ok && entry["effort"] == string(request.Thinking) {
						supported = true
						break
					}
				}
			}
		}
		if !supported {
			return nil, fmt.Errorf("installed judge client cannot verify thinking %q for model %q", request.Thinking, request.Invocation.Model)
		}
	}
	return matched, nil
}
