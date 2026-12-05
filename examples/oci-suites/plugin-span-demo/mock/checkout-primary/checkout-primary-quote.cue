// Hand-written: edit it directly.
examples: quote: {
	dispatch: []
	requestSchema: {}
	responseSchema: {
		status:    "200"
		mediaType: "application/json"
		body: {
			// total is the one real difference between the two surfaces.
			total:    10
			currency: "USD"
			items:    3
			// Differs on both sides by design, so ignore_fields has something to
			// suppress and the diff count stays at 1. Generated fresh on every
			// request, which is a truer test of ignore_fields than two fixed
			// strings would be.
			trace: string @gen(kind="string", prefix="primary-", length=8)
		}
	}
}
