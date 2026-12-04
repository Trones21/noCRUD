import argparse
import os
import sys
import time

### Local Utils
from runners.main import crud_flows_runners, request_flows_runners
from utils.db_client import DBClient
from utils.printing import print_group_separator
from utils.collector import collect_flows_by_folder
from utils import perf
from utils import results
from utils import selection

##### Import Manually Registered Flows

### Manually Registered

# Dictionary of request flows
REQUEST_FLOWS = {}

# Dictionary of crud flows - should not be multi-user or multi endpoint (except creating prerequisite objects)
CRUD_FLOWS = {}


def main():
    # Automatic registration - Currently flow functions must end in _flow to be collected
    collectedFlows: dict = {}
    try:
        collectedFlows = collect_flows_by_folder("flows/auto_registered")
    except Exception as e:
        print("Error collecting flows:", e)

    parser = argparse.ArgumentParser(description="Run backend user flow simulations.")
    parser.add_argument(
        "-s",
        "--serial",
        action="store_true",
        help="Run flows serially",
    )
    parser.add_argument(
        "-perf",
        "--perf",
        action="store_true",
        help="Persist request timings for this run and compare against the baseline",
    )
    parser.add_argument(
        "-json",
        "--json",
        metavar="PATH",
        help="Also write machine-readable results to this path",
    )
    parser.add_argument(
        "-v",
        "--verbose",
        action="count",
        default=0,
        help="-v prints every request (method, URL, headers, body); -vv adds every response",
    )

    # Selection. The same flags drive --list and a real run, so you can preview
    # exactly what will run, then drop -l to run it.
    parser.add_argument(
        "-f",
        "--flows",
        nargs="+",
        metavar="PATTERN",
        help="Select flows whose name matches any of these regexes (matched anywhere "
        "in the name, like grep or `go test -run`; use ^name$ for an exact name)",
    )
    parser.add_argument(
        "-x",
        "--exclude",
        nargs="+",
        metavar="PATTERN",
        help="Drop flows whose name matches any of these regexes",
    )
    parser.add_argument(
        "-crud",
        "--crud",
        action="store_true",
        help="Limit the selection to crud flows",
    )
    parser.add_argument(
        "-req",
        "--request_flows",
        action="store_true",
        help="Limit the selection to request flows",
    )
    parser.add_argument(
        "-coll",
        "--collected",
        action="store_true",
        help="Limit the selection to collected flows",
    )
    parser.add_argument(
        "-l",
        "--list",
        action="store_true",
        help="List the selected flows instead of running them (all flows if nothing is selected)",
    )

    args = parser.parse_args()

    #####################################
    # Selection
    #####################################
    groups = {
        "crud": CRUD_FLOWS,
        "request": REQUEST_FLOWS,
        "collected": collectedFlows,
    }
    scoped = [
        g
        for g, on in [
            ("crud", args.crud),
            ("request", args.request_flows),
            ("collected", args.collected),
        ]
        if on
    ]
    if scoped:
        groups = {g: groups[g] for g in scoped}

    something_selected = scoped or args.flows or args.exclude
    if not something_selected and not args.list:
        parser.error(
            "nothing selected: give -f PATTERN, -x PATTERN, -crud, -req or -coll "
            "(add -l to preview what a selection picks)"
        )

    try:
        selected = selection.select(groups, args.flows, args.exclude)
    except selection.SelectionError as e:
        parser.error(str(e))

    #####################################
    # Options that dont run any flows
    #####################################
    if args.list:
        if not something_selected:
            print_flow_listing(selected)
            return 0
        if selection.count(selected) == 0:
            print("No flows match that selection.")
            return 1
        print_flow_listing(selected, hide_empty=True)
        return 0

    if selection.count(selected) == 0:
        print("No flows match that selection. Registered flows:")
        print_flow_listing(groups)
        return 2

    #####################################
    # "Main"
    #####################################

    if args.verbose:
        # An env var rather than a parameter so parallel workers inherit it.
        os.environ["NOCRUD_VERBOSE"] = str(args.verbose)

    perf_run_dir = None
    if args.perf:
        os.environ["NOCRUD_PERF"] = "1"
        # Init in the parent so child processes (parallel mode) inherit the run id.
        run_id = perf.init_run()
        perf_run_dir = perf.RUNS_DIR / run_id
        print(f"⏱  Perf collection on — run id {run_id}")

    start_time = time.perf_counter()
    started_at = results.now_iso()
    flow_records = []

    is_parallel = True
    if args.serial:
        is_parallel = False
        # This is only done on the serial side - provision_env takes care of this in parallel mode
        print_group_separator("Initial Setup")
        db = DBClient()
        db.reset()

    # Run, keeping each group on the runner that understands its results
    print_group_separator("Run Flows")
    for group, flows in selected.items():
        if not flows:
            continue
        print(f"Flows to run: {list(flows.keys())}")
        runner = crud_flows_runners if group == "crud" else request_flows_runners
        flow_records += runner(list(flows.items()), parallel=is_parallel, kind=group)

    end_time = time.perf_counter()
    print("=" * 80)
    print(f"\nTest runner took: {end_time - start_time:.6f} seconds")

    # A failure to write results must not change the run's verdict — the flows
    # already told us what we came to find out.
    if args.json:
        try:
            results.write(
                args.json,
                results.build(
                    flow_records,
                    wall_ms=(end_time - start_time) * 1000,
                    mode="serial" if args.serial else "parallel",
                    started_at=started_at,
                ),
            )
            print(f"Results written to {args.json}")
        except Exception as e:
            print(f"Could not write results: {e}")

    if args.perf and perf_run_dir is not None:
        from perf_report import compare_and_print

        print_group_separator("Timings")
        compare_and_print(perf_run_dir)
        print(
            "\nSet this run as the baseline to compare against next time:\n"
            "  python perf_report.py --set-baseline"
        )


def print_flow_listing(groups, hide_empty=False):
    titles = {
        "crud": "CRUD FLOWS",
        "request": "REQUEST FLOWS",
        "collected": "COLLECTED FLOWS",
    }
    for group, flows in groups.items():
        if hide_empty and not flows:
            continue
        print(f"\n{titles.get(group, group.upper())}:")
        if not flows:
            print("  (none)")
        for name, fn in flows.items():
            doc = (fn.__doc__ or "").strip().splitlines()
            print(f"  {name} — {doc[0].strip()}" if doc else f"  {name}")


if __name__ == "__main__":
    sys.exit(main())
