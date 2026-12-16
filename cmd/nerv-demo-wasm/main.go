//go:build js && wasm

package main

import (
	"syscall/js"
)

func main() {
	api := js.Global().Get("Object").New()
	api.Set("ready", true)
	api.Set("engine", "go-wasm")

	api.Set("evaluateReleaseReadiness", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) < 1 {
			return `{"ready":false,"blockers":[],"error":"missing input"}`
		}
		return EvaluateReleaseReadinessJSON(args[0].String())
	}))

	api.Set("checkZoneFlow", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) < 1 {
			return `{"allowed":false,"error":"missing input"}`
		}
		return CheckZoneFlowJSON(args[0].String())
	}))

	api.Set("redactSecrets", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) < 1 {
			return ""
		}
		var extras []string
		for i := 1; i < len(args); i++ {
			if s := args[i].String(); s != "" {
				extras = append(extras, s)
			}
		}
		return RedactSecretsText(args[0].String(), extras...)
	}))

	api.Set("computeApprovalQuality", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) < 1 {
			return `{"error":"missing input"}`
		}
		return ComputeApprovalQualityJSON(args[0].String())
	}))

	api.Set("validateCaseTransition", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) < 1 {
			return `{"valid":false,"error":"missing input"}`
		}
		return ValidateCaseTransitionJSON(args[0].String())
	}))

	js.Global().Set("__nervCoreWasm", api)
	select {}
}
