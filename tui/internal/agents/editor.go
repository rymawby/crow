package agents

// NvimExecutableName is the editor resolved from PATH for the embedded editor.
// It is the user's own editor and is never resolved from a provider-controlled
// path.
const NvimExecutableName = "nvim"

// NvimAvailable reports whether Neovim is installed on this host. The probe is
// injected so tests never depend on the developer's installed editors.
func NvimAvailable(executableExists func(string) bool) bool {
	return executableExists != nil && executableExists(NvimExecutableName)
}

// NvimLaunch builds the launch for the embedded editor. It opens exactly the
// given draft path with no --clean, no -u NONE and no submit argument, so the
// host's existing Neovim configuration loads. The caller supplies the staging
// directory and environment; the original note is never passed here.
func NvimLaunch(path string, columns, rows int) Launch {
	if columns <= 0 {
		columns = 80
	}
	if rows <= 0 {
		rows = 24
	}
	return Launch{
		Executable: NvimExecutableName,
		Args:       []string{path},
		Columns:    columns,
		Rows:       rows,
	}
}
