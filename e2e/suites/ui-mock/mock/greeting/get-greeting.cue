// Fixture mock for the UI end-to-end tests.
examples: hello: {
	dispatch: [{
		from:  "query"
		param: "scenario"
		value: "hello"
	}]
	requestSchema: {
		headers: accept: "application/json"
		body: null
	}
	responseSchema: {
		status:    "200"
		mediaType: "application/json"
		headers: "x-mock-source": "ui-mock"
		body: message:            "hello from ui-mock"
	}
}
