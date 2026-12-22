package tools

// Builtin returns the standard tool set. approver is asked before any edit,
// before any file access outside the project and before any shell command that
// is not provably read-only.
func Builtin(approver Approver) []Tool {
	return []Tool{
		confine(approver, readFileTool()),
		confine(approver, listFilesTool()),
		confine(approver, repoMapTool()),
		bashTool(approver),
		confine(approver, editFileTool(approver)),
		confine(approver, codeSearchTool()),
		webSearchTool(),
	}
}
