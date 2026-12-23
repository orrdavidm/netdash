package cli

import "github.com/manasseh-fikadu/bield/internal/api"

func inferenceCommands() []*Command {
	return []*Command{
		{
			Name: "inference", Run: runInference,
			Summary: "list the model runners and models on every machine",
			What: "Bield finds model runners such as Ollama, vLLM and llama.cpp on machines whose agent reports them, " +
				"while finding them is turned on in Settings. " +
				"Runners are shown one row per model with their device, status, how Bield serves them, model, and state.",
			Flags: []Flag{
				{Name: "device", Arg: "device", Usage: "only the runners on this device"},
			},
		},
	}
}

func runInference(c *Call) error {
	var deviceID string
	if c.Given("device") {
		d, err := c.device(c.Str("device"))
		if err != nil {
			return err
		}
		deviceID = d.ID
	}
	cl, err := c.Client()
	if err != nil {
		return err
	}
	l, err := cl.Inference(c.Ctx, deviceID)
	if err != nil {
		return err
	}
	return c.Print(l, func(v *View) {
		if !l.Find {
			v.Line("Finding model runners is turned off.")
			return
		}
		deviceNames := make(map[string]string, len(l.Runners))
		t := v.Table("DEVICE", "RUNNER", "STATUS", "SERVED", "MODEL", "STATE")
		for _, r := range l.Runners {
			deviceNames[r.Device] = r.DeviceName
			status := r.Status
			if r.Status == "error" && r.Error != "" {
				status += " " + v.Paint(dim, "("+r.Error+")")
			}
			if r.Stale {
				status += " " + v.Paint(dim, "stale")
			}
			served := string(r.Served)
			if r.Served == api.InferenceServedNo && r.ServedReason != "" {
				served += " " + v.Paint(dim, "("+r.ServedReason+")")
			}
			if len(r.Models) == 0 {
				t.Row(r.DeviceName, r.Name, status, served, "-", "-")
				continue
			}
			for _, m := range r.Models {
				state := m.State
				if state == "" {
					state = "-"
				}
				t.Row(r.DeviceName, r.Name, status, served, m.ID, state)
			}
		}
		t.Write()
		if t.Len() == 0 {
			v.Line("No model runners found.")
		}
		for _, lo := range l.LeftOut {
			if lo.Count <= 0 {
				continue
			}
			name := deviceNames[lo.Device]
			if name == "" {
				name = lo.Device
			}
			v.Printf("%s: %d more left out (agent reports up to 20 runners and 200 models a runner).\n", name, lo.Count)
		}
	})
}
