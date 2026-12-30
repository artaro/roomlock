# 015: Experiment service, learning notes

The contract is [spec 015](../specs/015-experiment-service.md). This file explains the ideas behind it.

## Concepts

**A/B test.** Show some visitors the old design (the **control**) and the others the new one (the **treatment**), at the same time, and compare how many book. Comparing this month with last month doesn't work, because the season, the prices and the visitors changed too. When chance alone decides who sees what, the design is the only thing that differs between the two groups.

**Randomize by what?** The unit is the thing that gets a variant: a page view, a visitor or a signed-in user. By page view, one person would see prices change on every refresh. By user, everyone who hasn't signed in is left out, and that is most people on a search page. So we use a visitor: a random ID in a cookie. The cost is that one person on a phone and a laptop counts as two.

**Hashing for assignment.** We could pick a variant at random and store it. Then every page view needs a lookup, and a lost row changes what the visitor sees. A hash does it without storage: `sha256(experiment + visitor)` always gives the same number for the same input, and the numbers look random across visitors. Take it modulo 100, and "under 50" is half of them. The experiment's name must be part of the input. Without it, the same visitors land in the treatment of every experiment, and you can't tell which of the changes made them book.

**Exposure.** Being assigned to a variant isn't the same as seeing it. If the test is about the price on the hotel page, a visitor who left from the home page can't have been influenced. Counting them adds noise to both groups and hides a real difference. So the experiment counts visitors from the moment they saw the thing being tested, and only bookings after that moment.

**P-value.** Suppose the two designs are equally good. The groups will still differ a little, by luck. The p-value is the chance of a difference at least as big as the one you see, if luck were all there is. Under 0.05, we call it significant. It is **not** the chance that the new design is better, and a high p-value doesn't show that the designs are equal. It only says that this experiment can't tell. That is why our verdict is called `no_clear_difference`.

**Two-proportion z-test.** "Booked or not" is a proportion, such as 262 of 3,841. The test divides the difference between two proportions by its **standard error**, which is how much that difference would move around by luck. The answer, `z`, says how many standard errors away from zero we are, and beyond 1.96 is p < 0.05. [Penn State STAT 200: two independent proportions](https://online.stat.psu.edu/stat200/book/export/html/193).

**Sample size and power.** Before starting, decide the smallest change you care about. **Power** is the chance of finding it if it is really there, and 80% is the usual choice. Small changes need many visitors: going from 10% to 12% takes 3,841 per variant, and halving the change you look for takes about four times as many. A test with too few visitors usually says "no clear difference" even when there is one.

**Peeking.** The 5% false alarm rate is a promise about looking **once**. Check every day and stop when the number looks good, and you give luck many chances to fool you. In our simulation, 20 looks turned 5% into 25%. Most dashboards invite exactly this, because they show a live p-value. Ours shows nothing until the planned number of visitors has arrived. [Evan Miller: How not to run an A/B test](https://www.evanmiller.org/how-not-to-run-an-ab-test.html).

**Conversion window.** Someone who saw the page a minute ago hasn't had time to book. If they count as "didn't book", the rate depends on when you ask. So each visitor gets the same 7 days, and the result waits until the last one's 7 days are over. After that, nothing can change it.

**Sample ratio mismatch.** We asked for a 50/50 split. If 3,900 and 3,500 visitors arrive, something is broken: perhaps the new page crashes on some phones before it reports the exposure. The visitors who are missing aren't random, so the comparison is worthless, however good its p-value looks. A chi-square test checks how likely such a split is by luck. Large companies run this check on every experiment. [Fabijan et al.: Diagnosing sample ratio mismatch](https://www.microsoft.com/en-us/research/articles/diagnosing-sample-ratio-mismatch-in-a-b-testing/).

**A/A test.** Run the whole machine with two identical variants. It should find a difference about 5% of the time. More often means the machine is broken. We do this with simulated visitors, 10,000 experiments at a time, because it tests the plan, the split check and the z-test together.

**Simulated isn't real.** With simulated visitors we choose the true rates, so we can check whether the method finds them. That is evidence about the method, and says nothing about hotels or guests. Keep the two apart in the data, on the screen and in what you claim.

## Interview notes

"I wanted my booking site to answer questions like: does showing the total price first make more people book? The hard part isn't splitting visitors in two. It's not fooling yourself with the result.

"The most common mistake is looking at the numbers every day and stopping when they look good. I simulated it: with no real difference, looking 20 times found a 'significant' one in 25% of experiments instead of 5%. So my API plans the number of visitors before the start, and shows no rates until they have all come and had 7 days to book. After that, the verdict doesn't change.

"A visitor's variant comes from a hash of the experiment's name and a random visitor ID, so there is nothing to store or look up. The API records who really saw the change. Bookings arrive through the event stream I already had, in a new Kafka consumer. Then a two-proportion z-test gives the verdict, and a second test checks that the split itself isn't broken.

"My site has no real visitors, and I say so. Instead I proved the method with simulated ones, where I know the true answer. Over 10,000 experiments with no difference, it raised a false alarm in 5.03%. With a rise from 10% to 12%, it found it in 80.07%, and the plan was 80%. The simulated experiments are labelled everywhere, so nobody can mistake them for real results."

**Questions to expect**

- **Why not a live p-value?** It is wrong far more often than it says. A sequential test allows looking at any time and stays honest, but it is harder to explain and needs more visitors for the same power. It is what I would try next.
- **What does `no_clear_difference` mean?** That this experiment can't tell. It doesn't mean that the designs are equal.
- **Why does the hash include the experiment's name?** Without it, the same people would be in the treatment of every experiment, and I couldn't tell which change made them book.
- **What if a bug loses visitors of one variant?** The split check gives `invalid_split` and hides the rates, because the missing visitors aren't random.
- **What was the hardest bug?** Counting 100,000 visitors sometimes took 37 seconds instead of one. Postgres still believed that a table was empty and chose a slow query plan. Fresh statistics (`ANALYZE`) in the same transaction fixed it.

## Further reading

- [Always valid inference: bringing sequential analysis to A/B testing](https://arxiv.org/abs/1512.04922) (Johari, Pekelis, Walsh): how to look at any time and stay honest. It is the alternative that section 7 of the spec puts next.
- [Diagnosing sample ratio mismatch: a taxonomy and rules of thumb](https://www.lukasvermeer.nl/publications/papers/2019/07/25/diagnosing-sample-ratio-mismatch-in-online-controlled-experiments.html): the paper behind the split check, with common causes.
