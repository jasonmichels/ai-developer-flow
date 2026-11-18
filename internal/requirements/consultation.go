package requirements

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ConsultationRecord reads the saved input without recovering or changing the
// requirements review. Snapshot bytes are verified when the bundle is copied.
func (s *Service) ConsultationRecord(ctx context.Context, id string) (Record, error) {
	r, err := s.load(ctx, id)
	if err != nil {
		return r, err
	}
	if r.ContextHash != digest(r.Context) {
		return r, errors.New("saved requirements context identity changed")
	}
	if err := s.verifyConsultationArtifact(id, "context", r.Context, r.Artifacts.Context); err != nil {
		return r, err
	}
	if r.FinalAssessment != "" {
		if err := s.verifyConsultationArtifact(id, "final-assessment", r.FinalAssessment, r.Artifacts.Final); err != nil {
			return r, err
		}
	}
	return r, nil
}

func (s *Service) verifyConsultationArtifact(id, kind, body, path string) error {
	expected := filepath.Join(s.data, "artifacts", id, kind+"-"+digest(body)+".md")
	if path != expected {
		return fmt.Errorf("%s artifact identity changed", kind)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != int64(len(body)) {
		return fmt.Errorf("%s artifact changed", kind)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if string(b) != body {
		return fmt.Errorf("%s artifact changed", kind)
	}
	return nil
}
