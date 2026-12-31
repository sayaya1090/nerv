package delegate

import (
	"errors"
	"github.com/sayaya1090/nerv/sdk/agentruntime"
)

var ErrRuntimeUnavailable = errors.New("approved runtime unavailable")
var bundled = map[string]*agentruntime.Profile{"codex": agentruntime.Bundled("codex"), "magi": agentruntime.Bundled("magi"), "opencode": agentruntime.Bundled("opencode")}

func (d *CLIDelegate) profileArgs(write bool, cwd, schema, model string, budget float64, minutes int) ([]string, error) {
	p := d.cfg.profile
	if p == nil {
		if write {
			return BuildExecuteArgsWithModel(d.cfg.Harness, cwd, budget, minutes, model)
		}
		return BuildConsultArgsWithModel(d.cfg.Harness, cwd, schema, model)
	}
	if p.Runtime() != d.cfg.Harness {
		return nil, ErrRuntimeUnavailable
	}
	if err := ValidateModelName(model); err != nil {
		return nil, err
	}
	args := p.Args(write, cwd, schema, model, minutes)
	if err := AssertSafeArgs(args); err != nil {
		return nil, err
	}
	return args, nil
}
