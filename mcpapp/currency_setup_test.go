package mcpapp

import (
	"context"
	"strings"
	"testing"
)

func TestConsentCurrencyRequiresExplicitNativeBrowserConfirmation(t *testing.T) {
	c := fixture()
	spaces := c.Spaces
	var directoryReads, profileReads, saves int
	c.Spaces = func(ctx context.Context, owner string) ([]Space, error) {
		directoryReads++
		return spaces(ctx, owner)
	}
	var defaultCurrency string
	var knownSuggestion = "BRL"
	var unavailable bool
	c.CurrencySetup = &CurrencySetupService{
		Authenticate: func(ctx context.Context, token string) (context.Context, string, error) {
			switch token {
			case "browser":
				return ctx, "user", nil
			case "other":
				if !unavailable {
					return ctx, "another-user", nil
				}
			}
			return ctx, "", errAccess
		},
		Load: func(_ context.Context, owner string) (CurrencySetupView, error) {
			profileReads++
			if unavailable || owner != "user" {
				return CurrencySetupView{}, errLoad
			}
			return CurrencySetupView{PrimaryCurrency: defaultCurrency, Revision: "7", SuggestedCurrency: knownSuggestion}, nil
		},
		Confirm: func(_ context.Context, owner, revision, currency string) error {
			if owner != "user" || revision != "7" || currency != "BRL" {
				return errReview
			}
			defaultCurrency = currency
			saves++
			return nil
		},
		CountryCurrency: func(country string) (string, bool) { return "BRL", country == "BR" },
	}
	queryText := query().Encode()
	access := requestTo(t, c, "/mcp/grants", "browser", request{Query: queryText}, 200)
	if !strings.Contains(access, `"currency_setup":true`) || profileReads != 0 {
		t.Fatal(access, profileReads)
	}
	setup := func(token, queryText string, operation currencySetupRequest, code int) string {
		t.Helper()
		return requestTo(t, c, "/mcp/grants", token, request{Query: queryText, CurrencySetup: &operation}, code)
	}
	open := currencySetupRequest{Action: "open"}
	requestTo(t, c, "/mcp/consent", "browser", request{Query: queryText, CurrencySetup: &open}, 403)
	setup("browser", "", open, 400)
	setup("browser", queryText, currencySetupRequest{Action: "echo"}, 400)
	unavailable = true
	setup("other", queryText, open, 401)
	setup("browser", queryText, open, 503)
	unavailable = false
	review := setup("browser", queryText, open, 200)
	if !strings.Contains(review, `"suggested_currency":"BRL"`) || strings.Contains(review, "user") || profileReads != 2 || directoryReads != 1 || saves != 0 {
		t.Fatalf("consent setup read unexpected data: %s (%d profile, %d directory, %d saved)", review, profileReads, directoryReads, saves)
	}
	for country, want := range map[string]string{"BR": "BRL", "AA": "", "bad": ""} {
		lookup := setup("browser", queryText, currencySetupRequest{Action: "country", Country: country}, 200)
		if got := field(t, lookup, "suggested_currency"); got != want {
			t.Fatalf("%s: %s", country, got)
		}
	}
	approved := requestTo(t, c, "/mcp/consent", "browser", request{Query: queryText, Spaces: map[string]string{"one": "read"}}, 200)
	if !strings.Contains(approved, `"redirect"`) || saves != 0 || profileReads != 2 || directoryReads != 2 {
		t.Fatal(approved, saves, profileReads, directoryReads)
	}
	confirm := currencySetupRequest{Action: "confirm", Currency: "BRL", Revision: "7", Proof: field(t, review, "proof")}
	setup("other", queryText, confirm, 400)
	wrongRevision := confirm
	wrongRevision.Revision = "8"
	setup("browser", queryText, wrongRevision, 400)
	wrongCurrency := confirm
	wrongCurrency.Currency = "XYZ"
	setup("browser", queryText, wrongCurrency, 409)
	if saves != 0 {
		t.Fatal("an unreviewed choice changed the profile")
	}
	setup("browser", queryText, confirm, 200)
	if saves != 1 || defaultCurrency != "BRL" {
		t.Fatal("explicit confirmation did not save the selected currency")
	}
	knownSuggestion = "unavailable"
	if result := setup("browser", queryText, open, 200); strings.Contains(result, `"proof"`) || strings.Contains(result, `"suggested_currency"`) || !strings.Contains(result, `"primary_currency":"BRL"`) {
		t.Fatalf("onboarding offered to replace an existing default: %s", result)
	}
}
