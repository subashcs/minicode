package main

import "testing"

func TestSettingsSayWhereTheyCameFrom(t *testing.T) {
	t.Setenv("OLLAMA_MODEL", "")
	t.Setenv("OLLAMA_NUM_CTX", "not a number")
	if v, from := pick("-model", "", "OLLAMA_MODEL", defaultModel); v != defaultModel || from != "default" {
		t.Errorf("unset model = %q from %q", v, from)
	}
	if n, from := contextSize(0); n != defaultNumCtx || from != "default" {
		t.Errorf("unset context = %d from %q", n, from)
	}

	t.Setenv("OLLAMA_MODEL", "env-model")
	t.Setenv("OLLAMA_NUM_CTX", "4096")
	if v, from := pick("-model", "", "OLLAMA_MODEL", defaultModel); v != "env-model" || from != "OLLAMA_MODEL" {
		t.Errorf("model from env = %q from %q", v, from)
	}
	if v, from := pick("-model", "flag-model", "OLLAMA_MODEL", defaultModel); v != "flag-model" || from != "-model" {
		t.Errorf("model from flag = %q from %q", v, from)
	}
	if n, from := contextSize(0); n != 4096 || from != "OLLAMA_NUM_CTX" {
		t.Errorf("context from env = %d from %q", n, from)
	}
}
