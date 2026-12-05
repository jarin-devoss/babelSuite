// Hand-written: edit it directly.
examples: "return-state": {
	dispatch: []
	requestSchema: {
		headers: "x-request-id": "req-100"
		body: null
	}
	responseSchema: {
		status:    "200"
		mediaType: "application/json"
		headers: "x-mock-source": "returns-state"
		body: {
			status:      string @resolve(path="state.status")
			profile:     string @resolve(path="state.profile")
			refundMode:  string @resolve(path="state.refundMode")
			returnId:    string @resolve(path="request.path.returnId")
			reviewQueue: string @resolve(path="state.reviewQueue")
			servedAt:    string @gen(kind="timestamp")
			servedBy:    string @resolve(path="request.headers.x-mock-node", fallback="apisix-sidecar")
			traceId:     string @gen(kind="uuid")
		}
	}
}
