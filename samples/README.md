# Samples

`rome-two-days.json` is how an AI agent might write down this request:

> 2 days in Rome from 3 December 2026, museums in the morning, at most 1 km between sights, no
> churches, I want the Pantheon and the Colosseum. Rain is forecast for the second day.

```bash
bin/atlas plan --city rome --constraints samples/rome-two-days.json \
  --request "2 days in Rome from 3 December 2026, museums in the morning, at most 1 km between sights, no churches, I want the Pantheon and the Colosseum. Rain is forecast for the second day."
```

What to expect:
- **Grounding** drops the must-see "Eiffel Tower", because the request does not name it.
- **Walking limit.** It turns "at most 1 km" into 13 minutes, replacing the 15 that was written down.
- **Pantheon.** It is planned although it is a church: a place the traveller names wins over a
  category they avoid.
- **Day 2.** Only indoor places, because of the rain.
- **Checks.** `checks.all_rules_kept` is `true`.
