examples: {
	rain: {
		dispatch: [{
			from:  "query"
			param: "city"
			value: "london"
		}]
		requestSchema: {}
		responseSchema: {
			status:    "200"
			mediaType: "application/json"
			body: forecast: "rain"
		}
	}
	sun: {
		dispatch: [{
			from:  "query"
			param: "city"
			value: "cairo"
		}]
		requestSchema: {}
		responseSchema: {
			status:    "200"
			mediaType: "application/json"
			body: forecast: "sun"
		}
	}
}
