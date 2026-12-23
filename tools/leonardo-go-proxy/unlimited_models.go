package main

import _ "embed"

//go:embed unlimited_models.js
var unlimitedModelsJS string

// unlimitedModelsScript hides image/video models without the "Unlimited" tag.
func unlimitedModelsScript() string {
	return "<script data-tm-unlimited-models=\"1\">\n" + unlimitedModelsJS + "</script>"
}
