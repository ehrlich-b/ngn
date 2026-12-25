"""Compare UCI identity-control node counts across an opening panel."""


def node_count_changes(defaults, trial):
    """Count openings with a shared-depth change and with a final-total change."""
    changed = totals = 0
    for default_row, trial_row in zip(defaults, trial, strict=True):
        default_depths = dict(default_row["depths"])
        trial_depths = dict(trial_row["depths"])
        changed += any(default_depths[depth] != trial_depths[depth]
                       for depth in default_depths.keys() & trial_depths.keys())
        totals += default_row["total"] != trial_row["total"]
    return changed, totals
