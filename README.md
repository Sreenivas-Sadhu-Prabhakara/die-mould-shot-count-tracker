# Die & Mould Shot-Count Tracker

Keeps the shot count of every die and mould in a shop: runs, maintenance due at shot thresholds, where each tool is, and its cost per shot. One program, one data file, no internet needed.

Part of [Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/), free open-source tools for micro and small businesses in India and the Philippines. Explainer with a worked example: <https://sreenivas-sadhu-prabhakara.github.io/die-mould-shot-count-tracker/>

## What it does

- **Register**: number, type, owner, cavities, rated life, cost, place, and the shots already on the tool, marked as counted, estimated or not known.
- **Runs**: logged as shots, as parts (divided by the cavities running, rounded up), or as the reading of a counter fitted to the tool. With a counter, shots are the difference between readings, so a run nobody wrote down is still counted at the next reading.
- **Maintenance plans**: any number per tool, each every N shots, with a warning before. Recording the job starts its count from zero. A repair does not.
- **What needs attention**: overdue and due maintenance, rated life used up or nearly so, and anything that cannot be judged because a figure is missing.
- **Where is it**: the last place recorded, by whom and when, with a warning when the tool has run since or nobody has confirmed the place for 90 days. A run on the machine a tool is kept at confirms the place.
- **Cost per shot**: tool cost, upkeep and both together; the cost already spread and still to spread; and, for a retired tool, its whole cost over the shots it really made.
- **History**: every entry for a tool, to print or download as CSV. The whole register also downloads as CSV.

## Who it's for

Injection-moulding, die-casting and press shops with more tools than one person can keep in their head.

## How the figures are worked out

- **Count** = shots on the tool when registered + shots recorded since.
- **Maintenance** is *due* when the shots since it was last done reach the interval, and *overdue* past it. With no record of it being done, every shot the tool has made counts. If that total is not known either, it is shown as due.
- **Tool cost per shot** = cost still to spread ÷ shots left in the rated life. For a tool bought used, only the life after purchase carries the price. Changing the life or adding a refurbishment closes the balance at that count and spreads the rest afresh, so shots already made keep the cost they carried. Past the rated life the cost stops.
- **Upkeep per shot** = maintenance and repair costs recorded here ÷ shots recorded here. Jobs with no cost entered are counted and pointed out, not treated as free.
- **Order**: entries count in the order things happened, not the order they were typed.
- **Rounding**: money is held in whole paise or centavos and rates as exact fractions. Rates show four decimals and totals two, rounded half up, only when shown.

## Rules and conventions

No law or standard sets how a small shop counts shots or maintains its tooling, and the catalog entry names none. The tool applies no legal rule. One is worth knowing about:

| Rule | What it says | Source |
| --- | --- | --- |
| CBIC Circular No. 47/21/2018-GST, 8 June 2018, item 1 (India) | Moulds and dies a customer (OEM) owns and lends free of cost are not added to the value of the parts, except where the contract was for parts made with the maker's own moulds. Then their amortised cost must be added. **This tool does not decide which applies.** | [GST Council copy](https://gstcouncil.gov.in/sites/default/files/2024-06/circular_no.47.pdf), read 22 December 2026. Whether a later circular changes it was not checked. |

These are this tool's own conventions, not anyone's rule:

| Convention | Value |
| --- | --- |
| Warning before a plan falls due | a tenth of the interval, unless you set it |
| "Near the end of its rated life" | 90% used |
| Place not confirmed | 90 days |
| "Is this right?" on a run | more than 3 times the largest run so far; or, for a tool's first three runs, over a quarter of its rated life; or the same finishing minute as another run. Also asked: a run from before the time a plan's "shots since" figure was true, and a change of cavities on a tool with runs counted in parts, because neither figure is worked out again |

## Install and run

You need Go 1.25 or later and nothing else.

```sh
go build -o die-mould-shot-count-tracker .
./die-mould-shot-count-tracker

# another port or data file
./die-mould-shot-count-tracker -addr 127.0.0.1:8137 -data ~/tooling.json
```

Open <http://127.0.0.1:8080/>. Tests: `go vet ./... && go test ./...`.

## Your data

Everything is in the one file named by `-data`. It holds tool costs, customers' names and the names of the people who made entries. The file is readable only by the computer account that runs the program, and by anyone you give a copy or a backup. There is no password: anyone who can use that account, or open the page on that computer, can read and add entries. The program makes no outbound connection.

If the file is damaged, or another copy of the program changed it, the program says so and refuses to open it, or to save over it.

## Scope and accuracy

- It knows only what is typed in. Without a counter on the tool, a run nobody logs is missing from every figure.
- It gives no rated life and no maintenance interval. Those come from the toolmaker or your own records.
- It warns by shots only. A mould that stands idle and rusts is not flagged, and there are no calendar intervals.
- Warnings appear on the page. It sends no message.
- A counter must be entered when the tool is registered. One fitted after runs are logged cannot be added; carry on entering shots. A counter on the *press* counts every tool run on it, so enter those runs as shots.
- With a counter, shots between two readings count at the later one. Take a reading when maintenance is done, as the form asks.
- Entries are never overwritten: corrections and removals stay in the history with a name and a reason. Names are typed, not checked, and the file can be edited outside the program without a trace.
- Cost per shot is a costing figure for quoting. It is not depreciation for accounts or tax.
- Amounts are in one currency per tool, rupees or pesos, and are never added across tools.
- Not included: spare parts, loan agreements for customers' tools, reject tracking, several users over a network.

MIT licensed.
