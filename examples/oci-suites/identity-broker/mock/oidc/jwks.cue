// Identity provider login examples: one per provider the broker federates to.
// The provider is chosen by the `provider` query parameter.
"$schema": "https://schemas.babelsuite.dev/mock-exchange-source-v1.json"
suite: "identity-broker"
artifact: "mock/oidc/jwks.cue"
operationId: "begin-login"
adapter: "rest"
dispatcher: "apisix"
contractPath: "api/openapi/identity_broker.yaml#/paths/~1sessions~1login/post"
resolverUrl: "/internal/mock-data/identity-broker/broker-api/begin-login"
runtimeUrl: "/mocks/rest/identity-broker/broker-api/sessions/login?provider=oidc"
examples: {
  "oidc-admin": {
    dispatch: [{"from":"query","param":"provider","value":"oidc"}]
    requestSchema: {
      headers: {
        "content-type": "application/json"
      }
      body: {
        email: "admin@babelsuite.test"
      }
    }
    responseSchema: {
      status: "200"
      mediaType: "application/json"
      headers: {
        "set-cookie": string @gen(kind="string", prefix="bs_session=", length=16)
      }
      body: {
        provider: "oidc"
        redirect: "https://oidc-mock.internal/authorize"
        sessionId: string @gen(kind="string", prefix="sess_", length=16)
      }
    }
  }
  "saml-fallback": {
    dispatch: [{"from":"query","param":"provider","value":"saml"}]
    requestSchema: {
      headers: {
        "content-type": "application/json"
      }
      body: {
        email: "ops@company.test"
      }
    }
    responseSchema: {
      status: "200"
      mediaType: "application/json"
      headers: {
        "x-flow": "saml"
      }
      body: {
        provider: "saml"
        redirect: "https://saml-mock.internal/login"
        sessionId: string @gen(kind="string", prefix="sess_", length=16)
      }
    }
  }
  "ldap-directory": {
    dispatch: [{"from":"query","param":"provider","value":"ldap"}]
    requestSchema: {
      headers: {
        "content-type": "application/json"
      }
      body: {
        email: "svc@company.test"
      }
    }
    responseSchema: {
      status: "200"
      mediaType: "application/json"
      headers: {
        "x-flow": "ldap"
      }
      body: {
        provider: "ldap"
        redirect: ""
        sessionId: string @gen(kind="string", prefix="sess_", length=16)
      }
    }
  }
}
