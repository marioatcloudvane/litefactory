package codex

import (
	"errors"
	"fmt"
	"strings"
)

const denySupportedVersion = "0.160.0"

// In 0.160.0 model metadata can enable delegation despite features.multi_agent=false.
// config/mod.rs selects Disabled only after ruling out V2 and observing agents.enabled=false;
// tools/spec_plan.rs then omits both sets of native collaboration tools. Keep the version
// pin exact: config readability alone does not establish another version's tool behavior.
func validateDenyDelegation(generated, effective map[string]any) error {
	for _, layer := range []map[string]any{generated, effective} {
		if configMap(layer["agents"])["enabled"] != false || configMap(layer["features"])["multi_agent_v2"] != false {
			return errors.New("installed Codex cannot disable native delegation: agents.enabled and features.multi_agent_v2 must both remain false in protected and effective configuration")
		}
	}
	return nil
}

func validateDenyVersion(output string) error {
	if strings.TrimSpace(output) != "codex-cli "+denySupportedVersion {
		return fmt.Errorf("selected restrictions require Codex %s; installed runtime capabilities are not supported", denySupportedVersion)
	}
	return nil
}
