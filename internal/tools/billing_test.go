package tools_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/hypervisor-io/iaas-mcp-server/internal/tools"
)

func TestBillingTools_ReadAccountUsageAndInvoices(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /billing/account", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": map[string]any{"mode": "postpaid", "credit_limit": 500, "headroom": 379.5}})
	})
	mux.HandleFunc("GET /billing/usage/current", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": map[string]any{"period": "2026-12"}})
	})
	var query string
	mux.HandleFunc("GET /invoices", func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		writeJSON(w, http.StatusOK, map[string]any{"current_page": 1, "last_page": 1, "data": []any{map[string]any{"id": "i1", "total_minor": 11800}}})
	})
	mux.HandleFunc("GET /invoices/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": map[string]any{"id": r.PathValue("id"), "lines": []any{}}})
	})
	cs := connectSession(t, mux)

	var acct tools.ObjectResult
	unmarshalResult(t, callTool(t, cs, "user.billing.account", map[string]any{}), &acct)
	if acct.Object["mode"] != "postpaid" || acct.Object["headroom"] != 379.5 {
		t.Errorf("account = %+v", acct.Object)
	}
	var usage tools.ObjectResult
	unmarshalResult(t, callTool(t, cs, "user.billing.usage", map[string]any{}), &usage)
	if usage.Object["period"] != "2026-12" {
		t.Errorf("usage = %+v", usage.Object)
	}
	var list tools.ItemsResult
	unmarshalResult(t, callTool(t, cs, "user.billing.invoice_list", map[string]any{"status": "issued", "source": "usage"}), &list)
	if list.Count != 1 || list.Items[0]["id"] != "i1" || !strings.Contains(query, "status=issued") || !strings.Contains(query, "source=usage") {
		t.Errorf("list = %+v query %q", list, query)
	}
	var one tools.ObjectResult
	unmarshalResult(t, callTool(t, cs, "user.billing.invoice_get", map[string]any{"id": "i1"}), &one)
	if one.Object["id"] != "i1" {
		t.Errorf("get = %+v", one.Object)
	}
}

func TestBillingTools_ListPaymentMethods(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /billing/payment-methods", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": []any{map[string]any{"id": "m1", "last4": "4242", "is_default": true}}})
	})
	cs := connectSession(t, mux)
	var list tools.ItemsResult
	unmarshalResult(t, callTool(t, cs, "user.billing.payment_methods", map[string]any{}), &list)
	if len(list.Items) != 1 || list.Items[0]["last4"] != "4242" {
		t.Errorf("list = %+v", list.Items)
	}
}
