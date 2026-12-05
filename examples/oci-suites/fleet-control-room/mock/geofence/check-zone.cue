// Hand-written. The geo-fence service allows every zone except the airport apron.
examples: "airport-apron-is-restricted": {
	dispatch: [{
		from:  "body"
		param: "zone"
		value: "airport-apron"
	}]
	requestSchema: {
		headers: "content-type": "application/json"
		body: zone:              "airport-apron"
	}
	responseSchema: {
		status:    "200"
		mediaType: "application/json"
		body: {
			allowed: false
			reason:  "restricted airspace"
		}
	}
}
