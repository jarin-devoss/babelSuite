// Hand-written: edit it directly.
examples: {
	"approved-standard": {
		dispatch: [{
			from:  "query"
			param: "scenario"
			value: "approved"
		}]
		requestSchema: {
			headers: {
				"content-type":    "application/json"
				"x-suite-profile": "canary.yaml"
			}
			body: {
				amountCents:  4200
				orderId:      "ord_1001"
				returnReason: "damaged"
			}
		}
		responseSchema: {
			status:    "201"
			mediaType: "application/json"
			headers: "x-mock-source": "returns-approved"
			body: {
				status:     "approved"
				queue:      "auto"
				refundMode: "instant_credit"
				returnId:   string @gen(kind="int", prefix="ret_", min=1001, max=9999)
				servedAt:   string @gen(kind="timestamp")
				traceId:    string @gen(kind="uuid")
			}
		}
	}
	"manual-review": {
		dispatch: [{
			from:  "query"
			param: "scenario"
			value: "manual-review"
		}]
		requestSchema: {
			headers: {
				"content-type":    "application/json"
				"x-suite-profile": "peak.yaml"
			}
			body: {
				amountCents:  15900
				orderId:      "ord_2042"
				returnReason: "suspicious_activity"
			}
		}
		responseSchema: {
			status:    "202"
			mediaType: "application/json"
			headers: "x-review-queue": "manual"
			body: {
				status:     "manual_review"
				queue:      "manual"
				refundMode: "agent_review"
				returnId:   string @gen(kind="int", prefix="ret_", min=2000, max=9999)
				servedAt:   string @gen(kind="timestamp")
				traceId:    string @gen(kind="uuid")
			}
		}
	}
}
