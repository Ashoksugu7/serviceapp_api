package repository

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestTemplateAssignmentRoleMapping(t *testing.T) {
	url := os.Getenv("SERVICEOPS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("SERVICEOPS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	base, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	schema := "serviceops_template_test_" + hex.EncodeToString(random)
	if _, err := base.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = base.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE") }()
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema + ",pg_catalog"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	migrations, err := filepath.Glob("../../migrations/*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range migrations {
		sql, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	var company, role, staff, customer, actor string
	if err := pool.QueryRow(ctx, `INSERT INTO companies(name) VALUES('Test') RETURNING id::text`).Scan(&company); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO staff_roles(company_id,name) VALUES($1,'Technician') RETURNING id::text`, company).Scan(&role); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO staff(company_id,name,contact) VALUES($1,'Pat','123456') RETURNING id::text`, company).Scan(&staff); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO staff_role_assignments(company_id,staff_id,role_id) VALUES($1,$2,$3)`, company, staff, role); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO customers(company_id,name,contact) VALUES($1,'Customer','1234567890') RETURNING id::text`, company).Scan(&customer); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users(company_id,name,email,password_hash,role) VALUES($1,'Admin','template@example.test','hash','ADMIN') RETURNING id::text`, company).Scan(&actor); err != nil {
		t.Fatal(err)
	}
	store := NewCatalogStore(pool)
	template := ProfileTemplate{Name: "Repair", SuggestedPrefix: "RP", IsActive: true, Definition: TemplateDefinition{CatalogEntryMode: "MASTERS_ONLY", Fields: []map[string]any{{"key": "engineer", "label": "Engineer", "type": "staff_role", "config": map[string]any{"role_name": "Engineer"}}}, Statuses: []TemplateStatus{{Name: "Received", Initial: true}, {Name: "Assigned", StaffRole: "Engineer"}}}}
	template.Definition.OutStoreEnabled = true
	template.Definition.SentStatus = "Received"
	template.Definition.ReceivedStatus = "Assigned"
	created, err := store.SaveProfileTemplate(ctx, "", template)
	if err != nil {
		t.Fatal(err)
	}
	templateID := created["id"].(string)
	if _, err := store.AssignProfileTemplate(ctx, templateID, company, "Repair", "RP", nil); err == nil {
		t.Fatal("assignment without role mapping succeeded")
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM service_profiles WHERE company_id=$1`, company).Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed assignment created profile: %d %v", count, err)
	}
	profile, err := store.AssignProfileTemplate(ctx, templateID, company, "Repair", "RP", map[string]string{"Engineer": role})
	if err != nil {
		t.Fatal(err)
	}
	profileID := profile["id"].(string)
	var sentName, receivedName string
	if err := pool.QueryRow(ctx, `SELECT sent.name,received.name FROM service_profiles p JOIN service_profile_statuses sent ON sent.id=p.sent_status_id JOIN service_profile_statuses received ON received.id=p.received_status_id WHERE p.id=$1 AND p.out_store_enabled`, profileID).Scan(&sentName, &receivedName); err != nil || sentName != "Received" || receivedName != "Assigned" {
		t.Fatalf("Out-Store mapping: %s %s %v", sentName, receivedName, err)
	}
	template.Definition.Statuses[1].Name = "Changed in template"
	template.Definition.ReceivedStatus = "Changed in template"
	if _, err := store.SaveProfileTemplate(ctx, templateID, template); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT name FROM service_profile_statuses WHERE profile_id=$1 AND name='Assigned'`, profileID).Scan(&receivedName); err != nil {
		t.Fatalf("assigned profile changed after template edit: %v", err)
	}
	var mapped string
	if err := pool.QueryRow(ctx, `SELECT config->>'role_id' FROM service_profile_fields WHERE profile_id=$1 AND field_key='engineer'`, profileID).Scan(&mapped); err != nil || mapped != role {
		t.Fatalf("role mapping: %s %v", mapped, err)
	}
	request, err := store.CreateServiceRequest(ctx, ServiceRequestInput{CompanyID: company, ProfileID: profileID, ServiceDate: "2026-01-01", CustomerID: customer, CreatedBy: actor, FormData: map[string]any{"engineer": staff}})
	if err != nil {
		t.Fatal(err)
	}
	if request["status_name"] != "Assigned" {
		t.Fatalf("workflow status: %v", request["status_name"])
	}
}
