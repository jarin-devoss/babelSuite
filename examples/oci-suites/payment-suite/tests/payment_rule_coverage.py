"""Measures how much of payment-api its own rules are checked, in this process.

The service's source is already in the run's shared workspace, since the step
that started it was given it. This imports it, answers for the card processor,
and calls the functions behind each route. coverage.py runs this file and
writes what ran in payment_api.py as a Cobertura report.
"""
import payment_api


def processor(code):
    """Stands in for the card processor, answering code to every payment."""
    return lambda body, scenario: (code, {"paymentId": "ch_1"})


def pay(code, token="tok_visa", amount=1000):
    payment_api.ask_processor = processor(code)
    return payment_api.create_payment({"amount": amount, "currency": "usd", "cardToken": token, "merchantId": "m-117"})


# an authorized payment reaches the ledger
status, payment = pay(201)
assert status == 201 and len(payment_api.ledger) == 1, "an authorization must be posted: %s %s" % (status, payment)

# one parked for review does not: the rule the suite protects
status, parked = pay(202, token="tok_risky")
assert status == 202 and len(payment_api.ledger) == 1, "a payment parked for review must not be posted: %s %s" % (status, parked)

# under the strict strategy it is declined
payment_api.STRATEGY = "strict"
assert pay(202, token="tok_risky")[0] == 402, "strict must decline what is parked for review"
payment_api.STRATEGY = "standard"

assert pay(500)[0] == 502, "a processor that does not answer is not a payment"
assert payment_api.create_payment({"amount": -1})[0] == 400
assert payment_api.create_payment(None)[0] == 400

# refunds: part of it, more than is left, one that never was authorized
assert payment_api.create_refund({"paymentId": payment["paymentId"], "amount": 400})[0] == 201
assert payment_api.create_refund({"paymentId": payment["paymentId"], "amount": 700})[0] == 422
assert payment_api.create_refund({"paymentId": parked["paymentId"], "amount": 1})[0] == 422
assert payment_api.create_refund({"paymentId": "pay_none", "amount": 1})[0] == 404
assert payment_api.create_refund({})[0] == 400

print("payment rules hold", flush=True)
