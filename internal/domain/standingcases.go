package domain

// CaseRows are the rows of the table without their cells, nil when it has none.
func (t CaseTable) CaseRows() []CaseRow {
	var rows []CaseRow
	for _, r := range t.Rows {
		rows = append(rows, r.CaseRow)
	}
	return rows
}

// StandingCases is the case table the task's spec reads from the result versions of a run: the check output's newest
// standing version when the spec names a check.from, else the case tables of the newest standing version of the main
// output, in the spec's words. ok is false when that version does not exist yet, so a run that published nothing
// to read has no table and a run whose table is empty has an empty one.
func (s TaskSpec) StandingCases(versions []ResultVersion) (table CaseTable, ok bool) {
	if _, _, checked := s.Outputs.CheckFrom(); checked {
		return s.Outputs.CheckTable(versions)
	}
	standing, ok := StandingVersion(versions)
	if !ok {
		return CaseTable{}, false
	}
	return ReadCaseTable(standing.Summary, s.Words()), true
}
