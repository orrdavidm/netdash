package cli_test

import (
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/api/apitest"
	"github.com/manasseh-fikadu/bield/internal/cli"
	"github.com/manasseh-fikadu/bield/internal/inference"
	"github.com/manasseh-fikadu/bield/internal/settings"
	"github.com/manasseh-fikadu/bield/internal/store"
)

func newInferenceHub(t *testing.T, find bool) *apitest.Server {
	t.Helper()
	s := apitest.New(t, func(o *api.Options) {
		o.Inference = inference.NewStore()
	})
	if _, _, err := s.Options.Settings.Update(t.Context(), func(st *settings.Settings) error {
		st.Inference.Find = find
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !find {
		return s
	}
	now := time.Now()
	hubReport := `{"v":1,"runners":[{"port":11434,"bind":"loopback","kind":"ollama","status":"up","process":"ollama","models":[` +
		`{"id":"llama3.2:3b","state":"available","type":"text"},` +
		`{"id":"mistral-nemo:12b-instruct-2407-q4_K_M","state":"available","type":"text"},` +
		`{"id":"deepseek-r1:14b-qwen-distill-q4_K_M","state":"available","type":"text"},` +
		`{"id":"nomic-embed-text:latest","state":"available","type":"embedding"},` +
		`{"id":"qwen2.5-coder:32b-instruct-q4_K_M","state":"loaded","type":"text"}` +
		`]}],"leftOut":3}`
	if err := s.Options.Inference.Report(store.HubID, []byte(hubReport), now); err != nil {
		t.Fatal(err)
	}
	laptopReport := `{"v":1,"runners":[` +
		`{"port":8000,"bind":"all","kind":"vllm","status":"needs-key","process":"vllm","models":[{"id":"qwen3:8b","state":"available","type":"text"}]},` +
		`{"port":8080,"bind":"loopback","kind":"llama-server","status":"error","error":"HTTP 502 from /v1/models","process":"llama-server","models":[]}` +
		`],"leftOut":0}`
	if err := s.Options.Inference.Report("laptop", []byte(laptopReport), now); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRun_inference(t *testing.T) {
	t.Parallel()
	// With finding turned off, the table explains why there are no runners.
	off := newInferenceHub(t, false)
	run(t, off, apitest.LaptopIP, "inference").want(t, 0, "Finding model runners is turned off.", "")

	s := newInferenceHub(t, true)
	r := run(t, s, apitest.LaptopIP, "inference")
	r.want(t, 0, "STATE", "")
	// Every model on a multi-model runner gets its own row without truncation.
	for _, want := range []string{
		"Ollama",
		"llama3.2:3b",
		"mistral-nemo:12b-instruct-2407-q4_K_M",
		"deepseek-r1:14b-qwen-distill-q4_K_M",
		"nomic-embed-text:latest",
		"qwen2.5-coder:32b-instruct-q4_K_M",
		"loaded",
		"vLLM",
		"qwen3:8b",
		"available",
		"llama.cpp",
		"HTTP 502 from /v1/models",
		"3 more left out",
	} {
		r.want(t, 0, want, "")
	}
	// Each of the 5 Ollama models, 1 vLLM model, and 1 error runner with no models gets its own row.
	if rows := len(strings.Split(strings.TrimSpace(r.stdout), "\n")) - 1; rows != 8 {
		// 7 data rows + 1 leftOut line below the table.
		t.Errorf("inference output has %d lines after header, want 8:\n%s", rows, r.stdout)
	}
	// Runner with no models shows "-" for MODEL and STATE.
	var foundErrorRow bool
	for line := range strings.SplitSeq(r.stdout, "\n") {
		if strings.Contains(line, "llama.cpp") {
			foundErrorRow = true
			if !strings.Contains(line, "error (HTTP 502 from /v1/models)") {
				t.Errorf("error runner row = %q, want error detail", line)
			}
			fields := strings.Fields(line)
			if len(fields) < 2 || fields[len(fields)-2] != "-" || fields[len(fields)-1] != "-" {
				t.Errorf("error runner row fields = %q, want trailing - -", fields)
			}
		}
	}
	if !foundErrorRow {
		t.Errorf("inference output missing llama.cpp error row:\n%s", r.stdout)
	}

	// A viewer can read runners and models too.
	r = run(t, s, apitest.PhoneIP, "inference", "--device", "laptop")
	r.want(t, 0, "qwen3:8b", "")
	r.want(t, 0, "HTTP 502 from /v1/models", "")
	if strings.Contains(r.stdout, "llama3.2:3b") || strings.Contains(r.stdout, "more left out") {
		t.Errorf("inference --device laptop = %q, want only laptop's runners", r.stdout)
	}

	// --json returns the API payload.
	r = run(t, s, apitest.LaptopIP, "inference", "--json")
	r.want(t, 0, `"find": true`, "")
	r.want(t, 0, `"qwen2.5-coder:32b-instruct-q4_K_M"`, "")
	r.want(t, 0, `"HTTP 502 from /v1/models"`, "")
	r.want(t, 0, `"count": 3`, "")

	run(t, s, apitest.LaptopIP, "inference", "--device", "no-such-device").want(t, cli.ExitNotFound, "", "")
}

func TestMCP_inference(t *testing.T) {
	t.Parallel()
	s := newInferenceHub(t, true)
	if tools := toolNames(t, connectMCP(t, s, apitest.LaptopIP, "")); tools["inference"] == nil {
		t.Fatalf("tools without --allow-changes missing inference")
	}
	cs := connectMCP(t, s, apitest.LaptopIP, "")
	if text, isErr := callTool(t, cs, "inference", map[string]any{"device": "bield"}); isErr || !strings.Contains(text, "llama3.2:3b") || strings.Contains(text, "qwen3:8b") {
		t.Errorf("inference = %q, error %v", text, isErr)
	}
}
