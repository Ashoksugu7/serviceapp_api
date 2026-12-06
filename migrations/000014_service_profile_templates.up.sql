-- Platform templates are copied into company-owned profiles at assignment.
CREATE TABLE service_profile_templates (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL CHECK (btrim(name) <> '' AND char_length(name) <= 200),
    description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 4000),
    service_type text NOT NULL DEFAULT '' CHECK (char_length(service_type) <= 200),
    suggested_prefix text NOT NULL CHECK (suggested_prefix ~ '^[A-Z]{1,10}$'),
    definition jsonb NOT NULL CHECK (jsonb_typeof(definition) = 'object'),
    version integer NOT NULL DEFAULT 1 CHECK (version > 0),
    is_active boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE service_profiles
    ADD COLUMN source_template_id uuid REFERENCES service_profile_templates(id),
    ADD COLUMN source_template_version integer CHECK (source_template_version > 0),
    ADD CONSTRAINT service_profiles_source_template_pair CHECK ((source_template_id IS NULL) = (source_template_version IS NULL));
