package config

// AutoMemoryDirectory follows memdir/paths.ts: repository-controlled project
// settings cannot grant implicit writes to an arbitrary host directory.
func (l *Loader) AutoMemoryDirectory() (string, []ValidationError) {
	l = l.bounded()
	enabled := map[string]bool{}
	for _, source := range l.enabledSources() {
		enabled[source] = true
	}
	var result string
	var problems []ValidationError
	for _, source := range []string{SourceUser, SourceLocal, SourceFlag, SourcePolicy} {
		if !enabled[source] {
			continue
		}
		var data map[string]any
		if source == SourcePolicy {
			var errs []ValidationError
			data, errs = l.loadPolicySettings()
			problems = append(problems, errs...)
		} else if path := l.sourcePath(source); path != "" {
			var err *ValidationError
			data, err = l.parseFile(path)
			if err != nil {
				problems = append(problems, *err)
			}
		}
		if value, exists := data["autoMemoryDirectory"]; exists {
			dir, ok := value.(string)
			if !ok {
				problems = append(problems, ValidationError{Message: "autoMemoryDirectory must be a string"})
				continue
			}
			result = dir
		}
	}
	return result, problems
}
