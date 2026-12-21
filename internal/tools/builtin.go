package tools

// Builtin returns the standard tool set. approver is asked before any edit and
// before any shell command that is not provably read-only.
func Builtin(approver Approver) []Tool {
	return []Tool{
		readFileTool(),
		listFilesTool(),
		bashTool(approver),
		editFileTool(approver),
		codeSearchTool(),
		webSearchTool(),
	}
}
