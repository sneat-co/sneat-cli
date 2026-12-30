package mcpapp

import (
	"net/http"
	"regexp"
	"time"
)

var currencyCountryCode = regexp.MustCompile(`^[A-Z]{2}$`)

type currencySetupRequest struct {
	Action   string `json:"action"`
	Country  string `json:"country,omitempty"`
	Revision string `json:"revision,omitempty"`
	Currency string `json:"currency,omitempty"`
	Proof    string `json:"proof,omitempty"`
}

func (c Config) currencySetupReady() bool {
	s := c.CurrencySetup
	return s != nil && s.Authenticate != nil && s.Load != nil && s.Confirm != nil && s.CountryCurrency != nil
}

func (s *CurrencySetupService) currencyForCountry(country string) string {
	if s == nil || s.CountryCurrency == nil || !currencyCountryCode.MatchString(country) {
		return ""
	}
	code, ok := s.CountryCurrency(country)
	if !ok || !currencyCode.MatchString(code) {
		return ""
	}
	return code
}

// This action uses the consent origin but no connection grant. Merely loading
// permissions or approving access cannot call Confirm.
func (c Config) manageCurrencySetup(w http.ResponseWriter, r *http.Request, in request) {
	if r.URL.Path != "/mcp/grants" || !c.currencySetupReady() {
		reject(w, 403, "currency_setup_unavailable")
		return
	}
	if _, err := authorization(in.Query); err != nil {
		reject(w, 400, "invalid_authorization_request")
		return
	}
	s := c.CurrencySetup
	ctx, owner, err := s.Authenticate(r.Context(), bearer(r))
	if err != nil || owner == "" {
		reject(w, 401, "sign_in_again")
		return
	}
	action := *in.CurrencySetup
	review := cardSession{key: c.OriginSecret}
	const domain = "sneat/browser-currency-setup"
	now := time.Now()
	switch action.Action {
	case "open":
		view, err := s.Load(ctx, owner)
		if err != nil || view.Revision == "" {
			reject(w, 503, "currency_setup_unavailable")
			return
		}
		var proof string
		if view.PrimaryCurrency == "" {
			proof = review.sign(domain, [3]string{owner, in.Query, view.Revision}, now)
		}
		if !currencyCode.MatchString(view.PrimaryCurrency) {
			view.PrimaryCurrency = ""
		}
		if !currencyCode.MatchString(view.SuggestedCurrency) {
			view.SuggestedCurrency = ""
		}
		reply(w, 200, struct {
			CurrencySetupView
			Proof string `json:"proof,omitempty"`
		}{view, proof})
	case "country":
		reply(w, 200, map[string]string{"suggested_currency": s.currencyForCountry(action.Country)})
	case "confirm":
		if !currencyCode.MatchString(action.Currency) || !review.validates(domain, [3]string{owner, in.Query, action.Revision}, action.Proof, now) {
			reject(w, 400, "currency_review_required")
			return
		}
		if s.Confirm(ctx, owner, action.Revision, action.Currency) != nil {
			reject(w, 409, "currency_confirmation_failed")
			return
		}
		reply(w, 200, map[string]bool{"saved": true})
	default:
		reject(w, 400, "invalid_currency_setup_action")
	}
}
