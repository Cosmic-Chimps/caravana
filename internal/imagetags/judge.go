package imagetags

// The severities Judge counts, on the scale of internal/vulns (a higher number
// is more serious). Callers convert their own type to Severity.
const (
	SeverityHigh     = 3
	SeverityCritical = 4
)

// Finding is one known vulnerability of an image, as much of it as Judge needs.
type Finding struct {
	// Advisory is the advisory's ID (CVE-…, GHSA-…) and Package the package it
	// is in: together they identify a finding across images, since a finding's
	// own ID hashes the image's digest.
	Advisory, Package string
	Severity          int
	// Fixable says a fixed version exists.
	Fixable bool
	// KEV says the advisory is known to be exploited.
	KEV bool
}

// Counts is a number of findings by the two severities an update is judged on.
type Counts struct{ Critical, High int }

// Total is Critical plus High.
func (c Counts) Total() int { return c.Critical + c.High }

// Verdict is what a candidate image does to the findings of the live one.
type Verdict struct {
	// Scanned says both images have a stored result. Judge sets it; a caller
	// that has no result for one of them returns the zero Verdict instead.
	Scanned bool
	// Fixes are the fixable critical and high findings of the live image that
	// the candidate doesn't have.
	Fixes Counts
	// Remains are the fixable critical and high findings of the live image that
	// the candidate still has.
	Remains Counts
	// Adds are the critical and high findings of the candidate that the live
	// image doesn't have, fixable or not.
	Adds Counts
	// Better says updating is worth it: it fixes something and adds no critical
	// finding.
	Better bool
	// KEVFixed is how many of the fixed findings are known to be exploited.
	KEVFixed int
}

type key struct{ advisory, pkg string }

// byKey merges findings that name the same advisory in the same package: the
// most serious severity, fixable or known-exploited if any of them is.
func byKey(findings []Finding) map[key]Finding {
	out := make(map[key]Finding, len(findings))
	for _, f := range findings {
		k := key{f.Advisory, f.Package}
		if have, ok := out[k]; ok {
			f.Severity = max(f.Severity, have.Severity)
			f.Fixable = f.Fixable || have.Fixable
			f.KEV = f.KEV || have.KEV
		}
		out[k] = f
	}
	return out
}

func (c *Counts) add(severity int) {
	switch severity {
	case SeverityCritical:
		c.Critical++
	case SeverityHigh:
		c.High++
	}
}

// Judge compares the stored findings of the live image with those of a
// candidate, matching them on (advisory, package). Both slices are results of
// finished scans (an image with no findings is an empty slice).
func Judge(current, candidate []Finding) Verdict {
	cur, cand := byKey(current), byKey(candidate)
	v := Verdict{Scanned: true}
	for k, f := range cur {
		if !f.Fixable || (f.Severity != SeverityCritical && f.Severity != SeverityHigh) {
			continue
		}
		if _, still := cand[k]; still {
			v.Remains.add(f.Severity)
			continue
		}
		v.Fixes.add(f.Severity)
		if f.KEV {
			v.KEVFixed++
		}
	}
	for k, f := range cand {
		if _, had := cur[k]; !had {
			v.Adds.add(f.Severity)
		}
	}
	v.Better = v.Fixes.Total() > 0 && v.Adds.Critical == 0
	return v
}
