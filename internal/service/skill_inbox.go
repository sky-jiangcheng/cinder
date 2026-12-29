package service

import (
	"fmt"
	"path/filepath"

	"repotory/internal/db"
	"repotory/internal/domain"
)

// SkillSendReportToInbox files one written review report as an open inbox todo
// (S3 #13). It reuses the existing todo writer rather than duplicating inbox
// logic (ADR-0091: the inbox is the single home of pending items). Returns
// (nil, nil) when the same report is already an open todo.
func (s *Service) SkillSendReportToInbox(planID int64, projectID int64) (*domain.Todo, error) {
	plan, err := db.GetSkillApproval(s.db, planID)
	if err != nil {
		return nil, err
	}
	if plan.Status != "approved" {
		return nil, fmt.Errorf("approval card %d is not approved", planID)
	}
	if plan.ReportDir == "" {
		return nil, fmt.Errorf("write the report before adding it to the inbox")
	}
	title := fmt.Sprintf("Skill 审查报告 #%d · %s · %s", plan.ID, plan.Title, filepath.Base(plan.ReportDir))
	exists, err := db.HasTodoWithTitle(s.db, projectID, title)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, nil
	}
	return s.CreateTodo(projectID, title)
}
