"""Local sensitivity model: python3 dev/billing-cost-model.py [assumptions.json]."""
import json
import math
import sys
from pathlib import Path


def model(data):
    p, w = data["provider"], data["workspace"]
    revenue = max(data["minimum_usd"], w["compute_charge_usd"])
    factor = p["spot_fraction_of_on_demand"] if w["spot"] else 1
    compute = (w["task_hours"] + w["replacement_overlap_hours"]) * 3600 * factor * (
        w["vcpu"] * p["vcpu_second_usd"] + w["memory_gb"] * p["memory_gb_second_usd"]
    )
    included = (w["lambda_requests"] * p["lambda_request_usd"]
                + w["lambda_gb_seconds"] * p["lambda_gb_second_usd"]
                + w["build_minutes"] * p["build_minute_usd"]
                + w["transfer_gb"] * p["transfer_gb_usd"]
                + w["storage_gb_months"] * p["storage_gb_month_usd"])
    fees = revenue * data["payment_fraction"] + data["payment_fixed_usd"]
    variable = compute + included + fees + data["unattributed_and_overshoot_reserve_usd"]
    contribution = revenue - variable
    shared = data["shared_infrastructure_usd"]
    fixed = shared + data["control_plane_usd"]
    return {
        "revenue_per_workspace": round(revenue, 2),
        "variable_cost_per_workspace": round(variable, 2),
        "contribution_per_workspace": round(contribution, 2),
        "break_even_excluding_control_plane": math.ceil(shared / contribution) if contribution > 0 else None,
        "break_even_including_control_plane": math.ceil(fixed / contribution) if contribution > 0 else None,
        "scenarios": [{"customers": n, "monthly_surplus_including_control_plane": round(n * contribution - fixed, 2)} for n in data["customer_counts"]],
    }


if __name__ == "__main__":
    source = Path(sys.argv[1]) if len(sys.argv) > 1 else Path(__file__).with_name("billing-cost-assumptions.json")
    assumptions = json.loads(source.read_text())
    print(json.dumps({"assumptions": str(source), "result": model(assumptions)}, indent=2))
