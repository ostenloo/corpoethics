package extract

import (
	"slices"
	"testing"
)

func TestReconcileIssues(t *testing.T) {
	cases := []struct {
		name           string
		title, summary string
		in, want       []string
	}{
		{"wildfire verdict is not product safety",
			"PacifiCorp ordered to pay $70 million in punitive damages for 2020 Oregon wildfires",
			"PacifiCorp was ordered by a jury to pay $70 million in punitive damages to 17 homeowners affected by the 2020 Oregon wildfires.",
			[]string{"consumer.product_safety"}, []string{"env.pollution"}},
		{"bushfire from electrical infrastructure",
			"AusNet Black Saturday Bushfire Class Action Settlement",
			"AusNet settled a class action lawsuit related to the 2009 Black Saturday bushfires, which were caused by a failure in its electrical infrastructure.",
			[]string{"consumer.product_safety"}, []string{"env.pollution"}},
		{"derailment spill folds into pollution",
			"Cheakamus River derailment", "CN train derailment caused a caustic soda spill into the Cheakamus River.",
			[]string{"consumer.product_safety", "env.pollution"}, []string{"env.pollution"}},
		{"refinery fire keeps worker safety",
			"Plea deal for 2012 refinery fire",
			"Following a 2012 fire at the Richmond refinery that sent thousands to hospitals, Chevron pleaded no contest.",
			[]string{"consumer.product_safety", "labor.worker_safety"}, []string{"env.pollution", "labor.worker_safety"}},
		{"a real recall stays product safety",
			"Anker Power Bank Fire Hazard Recalls", "Anker recalled power banks due to fire hazards.",
			[]string{"consumer.product_safety"}, []string{"consumer.product_safety"}},
		{"a vehicle fire stays product safety",
			"Arcfox αS fire and emblem removal incident", "An Arcfox αS vehicle spontaneously caught fire in Hangzhou.",
			[]string{"consumer.product_safety"}, []string{"consumer.product_safety"}},
		{"injury story is not wage theft",
			"Tesla injury policy criticism", "Reports said Tesla under-reported workplace injuries at its Fremont factory.",
			[]string{"labor.wage_theft", "labor.worker_safety"}, []string{"labor.worker_safety"}},
		{"tipping case keeps wage theft",
			"DoorDash settles with DC AG over tipping policy",
			"DoorDash settled a lawsuit regarding its tipping policy and alleged manipulation of driver payouts.",
			[]string{"consumer.fraud_deception", "labor.wage_theft"}, []string{"consumer.fraud_deception", "labor.wage_theft"}},
		{"a lone code is never dropped",
			"Some labor controversy", "Something happened.",
			[]string{"labor.wage_theft"}, []string{"labor.wage_theft"}},
		{"airspace fine loses product safety",
			"Emirates fined for airspace violation in Iraq", "Regulators fined Emirates for entering closed airspace.",
			[]string{"consumer.product_safety", "consumer.fraud_deception"}, []string{"consumer.fraud_deception"}},
		{"trespass suit is not antitrust",
			"BNSF Railway Swinomish Tribe Trespassing Lawsuit",
			"A federal judge found BNSF Railway willfully trespassed by running oil trains across the reservation.",
			[]string{"gov.antitrust"}, []string{}},
		{"patent suit is not antitrust",
			"GSK v. Moderna Patent Infringement Lawsuit", "GSK sued Moderna alleging its vaccine infringed mRNA patents.",
			[]string{"gov.antitrust", "consumer.fraud_deception"}, []string{"consumer.fraud_deception"}},
		{"price-fixing stays antitrust",
			"Samsung settles Canadian DRAM price fixing case", "Samsung settled a class action over DRAM price-fixing.",
			[]string{"gov.antitrust"}, []string{"gov.antitrust"}},
		{"rate rigging stays antitrust",
			"Deutsche Bank Libor Scandal Settlement", "Deutsche Bank paid $2.5 billion over Libor rigging.",
			[]string{"gov.antitrust", "gov.securities_fraud"}, []string{"gov.antitrust", "gov.securities_fraud"}},
		{"gatekeeper rules stay antitrust",
			"Apple fined €500 million for Digital Markets Act violation", "The European Commission fined Apple.",
			[]string{"gov.antitrust"}, []string{"gov.antitrust"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ReconcileIssues(c.title, c.summary, c.in)
			if !slices.Equal(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}
