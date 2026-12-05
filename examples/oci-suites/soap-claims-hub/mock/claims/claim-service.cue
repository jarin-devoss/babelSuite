// Hand-written: edit it directly.
$schema:      "https://schemas.babelsuite.dev/mock-exchange-source-v1.json"
suite:        "soap-claims-hub"
artifact:     "mock/claims/claim-service.cue"
operationId:  "claim-service"
adapter:      "soap"
dispatcher:   "apisix"
contractPath: "api/wsdl/claims.wsdl#claimsService"
resolverUrl:  "/internal/mock-data/soap-claims-hub/claims-soap/claim-service"
runtimeUrl:   "/mocks/rest/soap-claims-hub/claims-soap/ClaimService"
examples: {
	GetClaimStatus: {
		dispatch: [{
			from:  "header"
			param: "soapaction"
			value: "urn:GetClaimStatus"
		}]
		requestSchema: {
			headers: {
				"content-type": "text/xml; charset=utf-8"
				soapaction:     "urn:GetClaimStatus"
			}
			body: """
				<?xml version="1.0" encoding="UTF-8"?>
				<soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/" xmlns:clm="urn:claims:v1">
				  <soapenv:Header/>
				  <soapenv:Body>
				    <clm:GetClaimStatusRequest>
				      <clm:ClaimId>clm_2048</clm:ClaimId>
				    </clm:GetClaimStatusRequest>
				  </soapenv:Body>
				</soapenv:Envelope>
				"""
		}
		responseSchema: {
			status:    "200"
			mediaType: "text/xml; charset=utf-8"
			headers: "x-mock-source": "soap-claim-status"
			body: string @compose("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<soapenv:Envelope xmlns:soapenv=\"http://schemas.xmlsoap.org/soap/envelope/\" xmlns:clm=\"urn:claims:v1\">\n  <soapenv:Body>\n    <clm:GetClaimStatusResponse>\n      <clm:ClaimId>clm_2048</clm:ClaimId>\n      <clm:Status>IN_REVIEW</clm:Status>\n      <clm:Owner>manual_queue</clm:Owner>\n      <clm:TraceId>", gen(kind="uuid"), "</clm:TraceId>\n      <clm:ServedAt>", gen(kind="timestamp"), "</clm:ServedAt>\n    </clm:GetClaimStatusResponse>\n  </soapenv:Body>\n</soapenv:Envelope>")
		}
	}
	SubmitClaim: {
		dispatch: [{
			from:  "header"
			param: "soapaction"
			value: "urn:SubmitClaim"
		}]
		requestSchema: {
			headers: {
				"content-type":    "text/xml; charset=utf-8"
				soapaction:        "urn:SubmitClaim"
				"x-suite-profile": "canary.yaml"
			}
			body: """
				<?xml version="1.0" encoding="UTF-8"?>
				<soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/" xmlns:clm="urn:claims:v1">
				  <soapenv:Header/>
				  <soapenv:Body>
				    <clm:SubmitClaimRequest>
				      <clm:PolicyNumber>PL-1024</clm:PolicyNumber>
				      <clm:LossType>water</clm:LossType>
				      <clm:Amount>4200</clm:Amount>
				    </clm:SubmitClaimRequest>
				  </soapenv:Body>
				</soapenv:Envelope>
				"""
		}
		responseSchema: {
			status:    "200"
			mediaType: "text/xml; charset=utf-8"
			headers: "x-mock-source": "soap-submit-claim"
			body: string @compose("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<soapenv:Envelope xmlns:soapenv=\"http://schemas.xmlsoap.org/soap/envelope/\" xmlns:clm=\"urn:claims:v1\">\n  <soapenv:Body>\n    <clm:SubmitClaimResponse>\n      <clm:ClaimId>clm_", gen(kind="int", min=1001, max=9999), "</clm:ClaimId>\n      <clm:Decision>APPROVED</clm:Decision>\n      <clm:Profile>", resolve(path="request.headers.x-suite-profile", fallback="local.yaml"), "</clm:Profile>\n      <clm:TraceId>", gen(kind="uuid"), "</clm:TraceId>\n      <clm:ServedAt>", gen(kind="timestamp"), "</clm:ServedAt>\n    </clm:SubmitClaimResponse>\n  </soapenv:Body>\n</soapenv:Envelope>")
		}
	}
}
