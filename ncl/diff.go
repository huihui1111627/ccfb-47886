package ncl

// DiffOp is one aligned line in a line diff.
type DiffOp struct {
	Op    DiffKind // " " context, "+" added, "-" removed
	OldNo int      // 1-based line number in the old file; 0 for additions
	NewNo int      // 1-based line number in the new file; 0 for deletions
	Text  string   // line content including its EOL
}

type DiffKind string

const (
	DiffContext DiffKind = " "
	DiffAdd     DiffKind = "+"
	DiffDelete  DiffKind = "-"
)

// LineDiff computes an LCS-based line diff between two NCL documents.
func LineDiff(oldSrc, newSrc string) []DiffOp {
	a := SplitLines(oldSrc)
	b := SplitLines(newSrc)
	al := make([]string, len(a))
	bl := make([]string, len(b))
	for i, l := range a {
		al[i] = l.Content + string(l.EOL)
	}
	for i, l := range b {
		bl[i] = l.Content + string(l.EOL)
	}
	n, m := len(al), len(bl)
	// dp[i][j] = LCS length of al[i:] and bl[j:].
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if al[i] == bl[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	var ops []DiffOp
	i, j := 0, 0
	for i < n || j < m {
		if i < n && j < m && al[i] == bl[j] {
			ops = append(ops, DiffOp{Op: DiffContext, OldNo: i + 1, NewNo: j + 1, Text: al[i]})
			i++
			j++
		} else if j < m && (i == n || dp[i][j+1] >= dp[i+1][j]) {
			ops = append(ops, DiffOp{Op: DiffAdd, OldNo: 0, NewNo: j + 1, Text: bl[j]})
			j++
		} else {
			ops = append(ops, DiffOp{Op: DiffDelete, OldNo: i + 1, NewNo: 0, Text: al[i]})
			i++
		}
	}
	return ops
}

// DiffStats summarizes a line diff.
type DiffStats struct {
	Added    int
	Removed  int
	Changed  int // physical differing lines: additions + deletions
	Context  int
	OldTotal int
	NewTotal int
}

// Stats counts operations in a diff.
func Stats(ops []DiffOp) DiffStats {
	var s DiffStats
	for _, op := range ops {
		switch op.Op {
		case DiffAdd:
			s.Added++
		case DiffDelete:
			s.Removed++
		case DiffContext:
			s.Context++
		}
		if op.OldNo > s.OldTotal {
			s.OldTotal = op.OldNo
		}
		if op.NewNo > s.NewTotal {
			s.NewTotal = op.NewNo
		}
	}
	s.Changed = s.Added + s.Removed
	return s
}
