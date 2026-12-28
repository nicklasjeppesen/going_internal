package types

// MigrationStatus tells whether one migration has run.
type MigrationStatus struct {
	Filename    string
	Ran         bool
	Batch       int64 // which run of migrate it was part of; 0 when it ran before that was recorded
	FileMissing bool  // it has run, but its file is gone
}
