package planning

import "context"

// ConsultationRecord verifies saved plan evidence without establishing
// agreement, refreshing live source, or advancing any review state.
func (s *Service) ConsultationRecord(ctx context.Context, id string) (Record, error) {
	r, err := s.load(ctx, id)
	if err != nil {
		return r, err
	}
	return r, s.verifyPlanEvidence(ctx, r)
}
