package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"serviceops360/api/internal/service"
)

type ProfileTemplate struct {
	Name            string             `json:"name"`
	Description     string             `json:"description"`
	ServiceType     string             `json:"service_type"`
	SuggestedPrefix string             `json:"suggested_prefix"`
	Definition      TemplateDefinition `json:"definition"`
	IsActive        bool               `json:"is_active"`
}

type TemplateDefinition struct {
	Fields           []map[string]any `json:"fields"`
	Statuses         []TemplateStatus `json:"statuses"`
	CatalogEntryMode string           `json:"catalog_entry_mode"`
	OutStoreEnabled  bool             `json:"out_store_enabled"`
	SentStatus       string           `json:"sent_status"`
	ReceivedStatus   string           `json:"received_status"`
}

type TemplateStatus struct {
	Name      string `json:"name"`
	Initial   bool   `json:"initial"`
	Closed    bool   `json:"closed"`
	StaffRole string `json:"staff_role"`
}

var templatePrefix = regexp.MustCompile(`^[A-Z]{1,10}$`)
var templateFieldKey = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

func validateTemplate(t ProfileTemplate) error {
	if strings.TrimSpace(t.Name) == "" || len(t.Name) > 200 || len(t.Description) > 4000 || len(t.ServiceType) > 200 || !templatePrefix.MatchString(t.SuggestedPrefix) {
		return service.Invalid("Provide a template name and an uppercase prefix of 1 to 10 letters.")
	}
	if t.Definition.CatalogEntryMode != "MASTERS_ONLY" && t.Definition.CatalogEntryMode != "SERVICE_ENTRY" {
		return service.FieldErrors{"definition.catalog_entry_mode": "must be MASTERS_ONLY or SERVICE_ENTRY"}
	}
	if len(t.Definition.Statuses) == 0 || len(t.Definition.Statuses) > 100 || len(t.Definition.Fields) > 100 {
		return service.Invalid("A template needs 1 to 100 statuses and at most 100 fields.")
	}
	initial, names := 0, map[string]bool{}
	for _, status := range t.Definition.Statuses {
		name := strings.TrimSpace(status.Name)
		if name == "" || len(name) > 200 || len(status.StaffRole) > 200 || names[strings.ToLower(name)] || (status.Initial && status.Closed) {
			return service.Invalid("Status names must be distinct and nonempty; the initial status cannot be closed.")
		}
		names[strings.ToLower(name)] = true
		if status.Initial {
			initial++
		}
	}
	if initial != 1 {
		return service.Invalid("Choose exactly one initial status.")
	}
	if t.Definition.OutStoreEnabled {
		sent, received := false, false
		for _, status := range t.Definition.Statuses {
			if status.Name == t.Definition.SentStatus && !status.Closed {
				sent = true
			}
			if status.Name == t.Definition.ReceivedStatus && !status.Closed {
				received = true
			}
		}
		if !sent || !received || t.Definition.SentStatus == t.Definition.ReceivedStatus {
			return service.Invalid("Choose two different open statuses for Out-Store sent and received.")
		}
	} else if t.Definition.SentStatus != "" || t.Definition.ReceivedStatus != "" {
		return service.Invalid("Enable Out-Store before selecting its statuses.")
	}
	keys := map[string]bool{}
	staffFields := map[string]bool{}
	for _, field := range t.Definition.Fields {
		key, _ := field["key"].(string)
		if !templateFieldKey.MatchString(key) || keys[key] {
			return service.Invalid("Field keys must be distinct.")
		}
		keys[key] = true
		validationField := field
		if field["type"] == "staff_role" {
			config, ok := field["config"].(map[string]any)
			role, roleOK := config["role_name"].(string)
			if !ok || !roleOK || strings.TrimSpace(role) == "" || len(role) > 200 || len(config) != 1 {
				return service.Invalid("A staff-role field must specify one nonempty role_name.")
			}
			if enabled, exists := field["enabled"].(bool); !exists || enabled {
				staffFields[role] = true
			}
			validationField = make(map[string]any, len(field))
			for k, v := range field {
				validationField[k] = v
			}
			validationField["config"] = map[string]any{"role_id": "00000000-0000-4000-8000-000000000001"}
		}
		if err := service.ValidateFieldDefinition(validationField, true); err != nil {
			return err
		}
	}
	for _, status := range t.Definition.Statuses {
		if status.StaffRole != "" && !staffFields[status.StaffRole] {
			return service.Invalid("Each workflow role must have an enabled staff-role field: " + status.StaffRole)
		}
	}
	return nil
}

func (s *CatalogStore) ListProfileTemplates(ctx context.Context) ([]map[string]any, error) {
	rows, err := s.pool.Query(ctx, `SELECT to_jsonb(t) FROM service_profile_templates t ORDER BY t.name,t.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		item, err := scanObject(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *CatalogStore) GetProfileTemplate(ctx context.Context, id string) (map[string]any, error) {
	item, err := scanObject(s.pool.QueryRow(ctx, `SELECT to_jsonb(t) FROM service_profile_templates t WHERE id::text=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return item, err
}

func (s *CatalogStore) SaveProfileTemplate(ctx context.Context, id string, t ProfileTemplate) (map[string]any, error) {
	if err := validateTemplate(t); err != nil {
		return nil, err
	}
	definition, err := json.Marshal(t.Definition)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid template definition", service.ErrValidation)
	}
	var item map[string]any
	if id == "" {
		item, err = scanObject(s.pool.QueryRow(ctx, `INSERT INTO service_profile_templates AS t(name,description,service_type,suggested_prefix,definition,is_active) VALUES($1,$2,$3,$4,$5,$6) RETURNING to_jsonb(t)`, strings.TrimSpace(t.Name), t.Description, t.ServiceType, t.SuggestedPrefix, definition, t.IsActive))
	} else {
		item, err = scanObject(s.pool.QueryRow(ctx, `UPDATE service_profile_templates t SET name=$2,description=$3,service_type=$4,suggested_prefix=$5,definition=$6,is_active=$7,version=version+1,updated_at=now() WHERE id::text=$1 RETURNING to_jsonb(t)`, id, strings.TrimSpace(t.Name), t.Description, t.ServiceType, t.SuggestedPrefix, definition, t.IsActive))
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return item, err
}

// AssignProfileTemplate copies a snapshot into company-owned rows atomically.
func (s *CatalogStore) AssignProfileTemplate(ctx context.Context, templateID, companyID, name, prefix string, roleMappings map[string]string) (map[string]any, error) {
	if strings.TrimSpace(name) == "" || len(name) > 200 || !templatePrefix.MatchString(prefix) {
		return nil, service.Invalid("Provide a profile name and an uppercase prefix of 1 to 10 letters.")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var raw []byte
	var version int
	err = tx.QueryRow(ctx, `SELECT definition,version FROM service_profile_templates WHERE id::text=$1 AND is_active FOR SHARE`, templateID).Scan(&raw, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var definition TemplateDefinition
	if err := json.Unmarshal(raw, &definition); err != nil {
		return nil, err
	}
	requiredRoles := map[string]bool{}
	for _, field := range definition.Fields {
		if field["type"] == "staff_role" {
			config, ok := field["config"].(map[string]any)
			if !ok {
				return nil, service.Invalid("Invalid staff-role field configuration.")
			}
			role, ok := config["role_name"].(string)
			if !ok || role == "" {
				return nil, service.Invalid("Invalid staff-role field configuration.")
			}
			requiredRoles[role] = true
		}
	}
	for _, status := range definition.Statuses {
		if status.StaffRole != "" {
			requiredRoles[status.StaffRole] = true
		}
	}
	for role := range requiredRoles {
		roleID := roleMappings[role]
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM staff_roles WHERE company_id::text=$1 AND id::text=$2)`, companyID, roleID).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			return nil, service.FieldErrors{"role_mappings": "Choose a company staff role for " + role}
		}
	}
	var profileID string
	err = tx.QueryRow(ctx, `INSERT INTO service_profiles(company_id,name,prefix,catalog_entry_mode,source_template_id,source_template_version) SELECT id,$2,$3,$4,$5,$6 FROM companies WHERE id::text=$1 RETURNING id::text`, companyID, strings.TrimSpace(name), prefix, definition.CatalogEntryMode, templateID, version).Scan(&profileID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	statusIDs := make(map[string]string, len(definition.Statuses))
	for i, status := range definition.Statuses {
		var statusID string
		if err := tx.QueryRow(ctx, `INSERT INTO service_profile_statuses(company_id,profile_id,name,sort_order,is_initial,is_closed) VALUES($1,$2,$3,$4,$5,$6) RETURNING id::text`, companyID, profileID, status.Name, i, status.Initial, status.Closed).Scan(&statusID); err != nil {
			return nil, err
		}
		statusIDs[status.Name] = statusID
		if status.StaffRole != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO service_profile_workflow_rules(company_id,profile_id,status_id,staff_role_id) VALUES($1,$2,$3,$4)`, companyID, profileID, statusID, roleMappings[status.StaffRole]); err != nil {
				return nil, err
			}
		}
	}
	if definition.OutStoreEnabled {
		sent, sentOK := statusIDs[definition.SentStatus]
		received, receivedOK := statusIDs[definition.ReceivedStatus]
		if !sentOK || !receivedOK || sent == received {
			return nil, service.Invalid("Invalid Out-Store status mapping in template.")
		}
		if _, err := tx.Exec(ctx, `UPDATE service_profiles SET out_store_enabled=true,sent_status_id=$3,received_status_id=$4 WHERE company_id=$1 AND id=$2`, companyID, profileID, sent, received); err != nil {
			return nil, err
		}
	}
	for i, field := range definition.Fields {
		configValue := field["config"]
		if field["type"] == "staff_role" {
			role := field["config"].(map[string]any)["role_name"].(string)
			configValue = map[string]any{"role_id": roleMappings[role]}
		}
		config, err := json.Marshal(configValue)
		if err != nil {
			return nil, err
		}
		required, _ := field["required"].(bool)
		enabled := true
		if value, ok := field["enabled"].(bool); ok {
			enabled = value
		}
		if _, err := tx.Exec(ctx, `INSERT INTO service_profile_fields(company_id,profile_id,field_key,label,field_type,required,enabled,sort_order,config) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, companyID, profileID, field["key"], field["label"], field["type"], required, enabled, i, config); err != nil {
			return nil, err
		}
	}
	item, err := scanObject(tx.QueryRow(ctx, `SELECT to_jsonb(p) FROM service_profiles p WHERE id=$1`, profileID))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return item, nil
}
