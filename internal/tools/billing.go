package tools

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hypervisor-io/terraform-provider-iaas/client"
)

// Billing read tools (postpaid phase 2, spec 17): the billing mode of the
// account, the open period's usage, and the invoices. All are reads, so none
// is confirm-gated. Paying an invoice moves money and is deliberately not a
// tool; the PDF is a binary download and is excluded in the manifest.

func init() {
	toolRegistrars = append(toolRegistrars, registerBillingTools)
}

type BillingInvoiceListInput struct {
	ListLimit
	Status string `json:"status,omitempty" jsonschema:"optional status filter: issued, partially_paid, paid, credited, written_off, cancelled or refunded"`
	Source string `json:"source,omitempty" jsonschema:"optional origin filter: usage (monthly usage invoice) or top_up"`
}

type BillingInvoiceGetInput struct {
	ID string `json:"id" jsonschema:"UUID of the invoice or credit note"`
}

func registerBillingTools(s *mcp.Server, deps Deps) {
	Register(s, deps, Spec{Name: "user.billing.account", Description: "Get the billing mode of the account (prepaid or postpaid) and its channel (panel when this platform issues and collects invoices, external when an external billing system does) with credit balance, held credit (applied to invoices after tax), credit limit, exposure, headroom under the limit, billing state, open invoices and the next invoice date. A postpaid account also gets a dunning object: overdue invoices, whether new services are paused, the suspension reason (overdue_invoice or credit_limit), the share of the credit limit in use and the approved termination date. Limit, exposure, headroom, next invoice date and dunning are null for a prepaid account."},
		func(ctx context.Context, cl *client.Client, _ EmptyInput) (ObjectResult, error) {
			return objectResult(cl.GetBillingAccount(ctx))
		})
	Register(s, deps, Spec{Name: "user.billing.usage", Description: "Get the charges of the open billing period (the current calendar month) grouped by service and resource, in credits, plus the credits of earlier usage that no invoice has claimed yet."},
		func(ctx context.Context, cl *client.Client, _ EmptyInput) (ObjectResult, error) {
			return objectResult(cl.GetBillingUsage(ctx))
		})
	Register(s, deps, Spec{Name: "user.billing.payment_methods", Description: "List the saved payment methods (cards) of the account: brand, last four digits, expiry, status and which one is the default, used for automatic charges of postpaid invoices. Never returns a token. Adding, removing or choosing a method is done in the panel."},
		func(ctx context.Context, cl *client.Client, _ AdminListInput) (ItemsResult, error) {
			return itemsResult(cl.ListPaymentMethods(ctx))
		})
	Register(s, deps, Spec{Name: "user.billing.invoice_list", Description: "List the tax invoices and credit notes of the account, newest first. Amounts are integer minor units of the invoice currency; amount_due_minor is what is still owed. billed_externally marks an invoice that an external billing platform collects."},
		func(ctx context.Context, cl *client.Client, in BillingInvoiceListInput) (ItemsResult, error) {
			return itemsResult(cl.ListInvoices(ctx, in.Status, in.Source))
		})
	Register(s, deps, Spec{Name: "user.billing.invoice_get", Description: "Get one invoice or credit note with its lines, tax breakdown and the payments applied to it. billed_externally, external_number, external_url and external_status are set when an external billing platform numbers and collects the invoice; such an invoice cannot be paid through the panel."},
		func(ctx context.Context, cl *client.Client, in BillingInvoiceGetInput) (ObjectResult, error) {
			return objectResult(cl.GetInvoice(ctx, in.ID))
		})
}
