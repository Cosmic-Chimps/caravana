package service

import (
	"fmt"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// Findings in Caravana's own images (feature 065, plan D6). A finding in an image the owner can't change is
// stated, not alarmed about: the Security views say whose image it is, the deploy gate warns instead of refusing,
// an app is never raised for it, and one needs-you item per image (caravana_image_vulnerable) tells the admins.
// The words are in this file and in ProblemParts, once each; the designer rules on them (contracts/console.md).

// CaravanaFix is what each finding of a Caravana image says to do (ScanFinding.Remediation), where the scanner's
// own words say to rebuild the image.
const CaravanaFix = "A Caravana update brings the fix."

// ownImageName is the console's name for image ("Caddy for static sites") when it is one of Caravana's own
// images (nomadjob.OwnImageOf), and ok.
func (s *Service) ownImageName(image string) (name string, ok bool) {
	o, ok := s.ownImage(image)
	return o.Name, ok
}

// ownStatic says image is one of Caravana's own images for serving static sites, the current pin or an earlier
// release's.
func (s *Service) ownStatic(image string) bool {
	o, ok := s.ownImage(image)
	return ok && o.Role == nomadjob.OwnRoleStatic
}

// caravanaImageGateWarning is the deploy gate's warning for a service whose image is Caravana's own and has a
// fixable critical finding: the deploy goes on, since the owner can't change that image.
func caravanaImageGateWarning(i int, service, name string) app.Warning {
	return app.Warning{
		Field: fmt.Sprintf("services[%d].image", i),
		Message: fmt.Sprintf("%s's image is Caravana's own (%s) and has a fixable critical vulnerability. %s",
			service, name, CaravanaFix),
	}
}

// caravanaImageParts is the one wording of a caravana_image_vulnerable item: the image (short, in mono, with the
// console's name), how many apps run it, how many fixable packages it has and the worst of them. The
// notification and the Operator banner draw these parts too.
func caravanaImageParts(it AttentionItem) []TextPart {
	return parts("Caravana's own image ", mono(nomadjob.ShortImage(it.Image)), " ("+it.ImageName+"), used by ",
		plural(it.UsedBy, "app")+", has "+plural(it.Fixable, "fixable package")+", the worst ",
		mono(it.Package), " ", mono(it.PackageVersion), " (", mono(it.Advisory), ", "+it.Severity+
			"). It clears when a Caravana update pins a fixed image.")
}

// SetOwnImageForTests replaces what counts as one of Caravana's own images (nomadjob.OwnImageOf), so a test of
// another package can name the image its fake registry hands out. Call it before the first deploy.
func (s *Service) SetOwnImageForTests(own func(ref string) (nomadjob.OwnImage, bool)) {
	s.ownImage = own
}
