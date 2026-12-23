package cli

import "slices"

func init() {
	commands = slices.Concat(
		basicCommands(),
		deviceCommands(),
		relayCommands(),
		alertCommands(),
		eventCommands(),
		checkCommands(),
		lanCommands(),
		dockerCommands(),
		controlCommands(),
		diskCommands(),
		fileCommands(),
		editorCommands(),
		desktopCommands(),
		aiCommands(),
		threadCommands(),
		inferenceCommands(),
		adminCommands(),
		tokenCommands(),
		completionCommands(),
		mcpCommands(),
	)
}
