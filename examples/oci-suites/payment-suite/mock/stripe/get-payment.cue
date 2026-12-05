// Hand-written: edit it directly.
examples: found: responseSchema: {
	status:    "200"
	mediaType: "application/json"
	headers: "cache-control": "no-store"
	body: {
		paymentId:   "" @template("{{ request.path.paymentId }}")
		status:      "" @template("{{ state.status || 'authorized' }}")
		ledgerState: "" @template("{{ state.ledgerState || 'posted' }}")
		profile:     "" @template("{{ request.headers.x-suite-profile || state.profile }}")
	}
}
