// Hand-written. The webhook provider accepts a message, and refuses the one sent to
// fail@example.test, which is how a suite makes a send fail on purpose.
examples: "provider-refuses": {
	dispatch: [{
		from:  "body"
		param: "recipient"
		value: "fail@example.test"
	}]
	requestSchema: {
		headers: "content-type": "application/json"
		body: {
			recipient: "fail@example.test"
			subject:   "any"
			body:      "any"
		}
	}
	responseSchema: {
		status:    "503"
		mediaType: "application/json"
		body: error: "the webhook provider is unavailable"
	}
}
