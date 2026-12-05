// Hand-written. The telemetry service queues a frame, and refuses the one from vh-bad.
examples: "refuses-bad-vehicle": {
	dispatch: [{
		from:  "body"
		param: "vehicleId"
		value: "vh-bad"
	}]
	requestSchema: {
		headers: "content-type": "application/json"
		body: {
			vehicleId: "vh-bad"
			battery:   -1
			speed:     0
		}
	}
	responseSchema: {
		status:    "422"
		mediaType: "application/json"
		body: {
			accepted: false
			error:    "frame refused"
		}
	}
}
