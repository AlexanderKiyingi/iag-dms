package models

type PermissionDescriptor struct {
	Name        string
	Description string
}

// PermAttachments lets staff in any app use the shared file store: upload, list
// and download the files of the app they are using. dms.view_overview (the
// Distribution tower) still sees every app's files.
const PermAttachments = "dms.attachments"

func PermissionDescriptors() []PermissionDescriptor {
	return []PermissionDescriptor{
		{Name: "dms.view_overview", Description: "View distribution tower"},
		{Name: "dms.view_outlets", Description: "View outlet universe"},
		{Name: "dms.manage_outlets", Description: "Create and update outlets"},
		{Name: "dms.view_orders", Description: "View secondary orders"},
		{Name: "dms.manage_orders", Description: "Create and update orders"},
		{Name: "dms.field_checkin", Description: "Field check-in and visit reports"},
		{Name: "dms.view_finance", Description: "View finance and invoices"},
		{Name: "dms.manage_invoices", Description: "Create invoices"},
		{Name: "dms.manage_claims", Description: "Create claims"},
		{Name: "dms.view_secondary", Description: "View the secondary-sales desk: van loads, retailer invoices, collections, returns, van closes"},
		{Name: "dms.manage_secondary", Description: "Record van loads, retailer invoices, collections, returns, van closes, rep targets and damage claims"},
		{Name: "dms.manage_schemes", Description: "Create and budget trade schemes"},
		{Name: "dms.override_credit", Description: "Supervisor: override an outlet's credit limit on a retailer invoice (reason is logged)"},
		{Name: "dms.manage_promotions", Description: "Create trade promotions"},
		{Name: "dms.manage_dispatch", Description: "Create dispatch trips"},
		{Name: "dms.manage_pricing", Description: "Create, edit and approve pricing templates"},
		{Name: "dms.manage_approval_chains", Description: "Edit who approves pricing templates"},
		{Name: "dms.run_reports", Description: "Run and export reports"},
		{Name: "dms.insights.read", Description: "View distribution signals and analytics"},
		{Name: "dms.audit.read", Description: "View audit log"},
		{Name: "dms.audit.create", Description: "Append audit entries"},
		{Name: "dms.admin.read", Description: "View admin monitoring"},
		{Name: "dms.admin.update", Description: "Admin operational actions"},
		{Name: PermAttachments, Description: "Upload and read file attachments in the app being used (every IAG app stores its files here)"},
	}
}

func PermissionCatalogData() map[string]any {
	keys := []string{
		"dms.view_overview", "dms.view_outlets", "dms.manage_outlets",
		"dms.view_orders", "dms.manage_orders", "dms.field_checkin",
		"dms.view_finance", "dms.manage_invoices", "dms.manage_claims",
		"dms.view_secondary", "dms.manage_secondary", "dms.manage_schemes", "dms.override_credit",
		"dms.manage_promotions", "dms.manage_dispatch", "dms.manage_pricing", "dms.run_reports",
		"dms.insights.read", "dms.audit.read", "dms.audit.create",
		"dms.admin.read", "dms.admin.update", PermAttachments,
	}
	roleLabels := make(map[string]string, len(Roles))
	for id, spec := range Roles {
		roleLabels[id] = spec.Label
	}
	builtin := make([]string, 0, len(Roles))
	for id := range Roles {
		builtin = append(builtin, id)
	}
	return map[string]any{
		"modules":      []string{"distribution", "field", "logistics", "finance", "intelligence", "admin"},
		"allKeys":      keys,
		"roleLabels":   roleLabels,
		"builtinRoles": builtin,
	}
}

func BuiltinRolesPermissions() map[string]any {
	out := make(map[string]any, len(Roles))
	for id, spec := range Roles {
		out[id] = map[string]any{
			"label": spec.Label, "full": spec.Full, "pages": spec.Pages, "modals": spec.Modals,
		}
	}
	return map[string]any{"roles": out}
}
