// Hand-written. The promo catalog: two products in stock and one sold out.
examples: "promo-grid": {
	dispatch: [{
		from:  "query"
		param: "scenario"
		value: "promo"
	}]
	requestSchema: {
		headers: accept: "application/json"
		body: null
	}
	responseSchema: {
		status:    "200"
		mediaType: "application/json"
		body: {
			campaign: "spring-promo"
			products: [
				{
					name:  "Starter Keyboard"
					price: 4900
					sku:   "sku_1001"
				},
				{
					name:  "Launch Headset"
					price: 12900
					sku:   "sku_2024"
				},
				{
					name:  "Sold-out Mouse"
					price: 2500
					sku:   "sku_4040"
				},
			]
		}
	}
}
