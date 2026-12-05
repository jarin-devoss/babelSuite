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
		headers: "x-mock-source": "load-mock"
		body: message:            "hello from load-mock"
	}
}
