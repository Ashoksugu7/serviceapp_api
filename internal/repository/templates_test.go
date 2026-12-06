package repository

import "testing"

func TestValidateTemplate(t *testing.T) {
	valid := ProfileTemplate{Name: "Repairs", SuggestedPrefix: "RP", Definition: TemplateDefinition{CatalogEntryMode: "MASTERS_ONLY", Statuses: []TemplateStatus{{Name: "Received", Initial: true}, {Name: "Done", Closed: true}}}}
	if err := validateTemplate(valid); err != nil {
		t.Fatal(err)
	}
	invalid := valid
	invalid.Definition.Statuses = []TemplateStatus{{Name: "Done", Initial: true, Closed: true}}
	if err := validateTemplate(invalid); err == nil {
		t.Fatal("closed initial status accepted")
	}
	invalid = valid
	invalid.Definition.Statuses = []TemplateStatus{{Name: "Received"}}
	if err := validateTemplate(invalid); err == nil {
		t.Fatal("template without initial status accepted")
	}
	invalid = valid
	invalid.Definition.Fields = []map[string]any{{"key": "condition", "label": "Condition", "type": "choice", "config": map[string]any{"options": []any{}}}}
	if err := validateTemplate(invalid); err == nil {
		t.Fatal("choice without options accepted")
	}
	withRole := valid
	withRole.Definition.Statuses = []TemplateStatus{{Name: "Received", Initial: true}, {Name: "Assigned", StaffRole: "Engineer"}}
	if err := validateTemplate(withRole); err == nil {
		t.Fatal("workflow role without a staff field accepted")
	}
	withRole.Definition.Fields = []map[string]any{{"key": "engineer", "label": "Engineer", "type": "staff_role", "config": map[string]any{"role_name": "Engineer"}}}
	if err := validateTemplate(withRole); err != nil {
		t.Fatalf("staff-role template rejected: %v", err)
	}
	withRole.Definition.Fields[0]["enabled"] = false
	if err := validateTemplate(withRole); err == nil {
		t.Fatal("workflow role with disabled field accepted")
	}
	invalid = valid
	invalid.Definition.OutStoreEnabled = true
	invalid.Definition.SentStatus = "Received"
	invalid.Definition.ReceivedStatus = "Received"
	if err := validateTemplate(invalid); err == nil {
		t.Fatal("identical Out-Store statuses accepted")
	}
}
