---
name: building-features
description: How to take a wish ("customers should be able to book a time") to a finished and checked feature in a Going app — what to ask, a short plan, one small part at a time, looking at the pages, finding the cause of a fault, and what to ask before doing. Use first for a new feature, page or app, a larger change, or something that doesn't work, and before calling anything done.
---

# Building features

The person who asks may never read the code. They judge what they see and can use, so finding the faults is your job,
not theirs. Talk about what the app does, in their language and without technical words they haven't used.

The other skills say how the code is written. This one is the way from a wish to something that works. A small change
(a text, a colour, a clear fault) skips steps 1 and 2, never 4 and 5.

## 1. Understand the wish

- Read the app's own skill (`project-rules` in the template) and the code closest to the wish first. Don't ask what they
  answer.
- Ask only what the person alone can decide and what changes the result: who uses it, who may see and change what, what
  must be remembered, what happens when something is cancelled, full, late or deleted. At most four questions at a
  time, each with the answer you would choose.
- Decide the rest yourself, the most ordinary way, and say what you chose.

## 2. Make a short plan

- Split the wish into parts that can each be seen and used. The first is the smallest that works from end to end:
  "a customer can book a time", before "and get a mail about it".
- Write the plan in a few lines: the parts in order, what is stored, and what is left out. Get a yes before building
  when there is more than one part or something new is stored.

## 3. Build one part

- **Follow the code that is there.** Look at the nearest page, model and test, and do the same. Two ways of doing one
  thing is worse than one that isn't the best. If a way is wrong or unsafe, say so instead of adding a second.
- Make the smallest change that does it. No settings, layers or features nobody asked for.
- The order of the work is in `writing-going-apps`, "Adding a feature". Write the tests with the code, also for what
  must *not* be possible.
- Finish and show one part before starting the next.

## 4. Look at it

The tests being green is not enough. Run the app as in `testing-going-apps`, "A separate instance", and use the feature
as the person would, in a browser if you have one:

| Try | It should |
| --- | --- |
| The whole way through, from the menu or the front page | be found without knowing the address, and work |
| A form that is empty, wrong, or sent twice | say what is wrong by the field and keep what was typed |
| No data yet, one row, and many | say what to do first, and still be readable |
| A very long name or text | not break the page |
| A phone (375 pixels wide) | need no sideways scrolling, and have buttons that can be hit |
| Without a login, and as someone who may not | send to the login, or answer 403 or 404 |
| The browser's console and the app's log | have no new errors |

- **Take a screenshot before and after** when the look changes, and look at both yourself. Show them if you can. Keep
  them outside the repository.
- Compare with the app's other pages: same buttons, spacing, words and places for things.
- Without a browser, fetch the pages with `curl -k`, and say that nobody has seen them yet.

## 5. Criticise your own change

Read the whole diff as if someone else wrote it, and try to break it. Fix what you find before you say it is done:

- Can someone see or change something that isn't theirs, by changing an id in the address or the form?
- What happens to the data that is there already, and to the pages that use it?
- Is there a query per row, a column that is searched or sorted without an index, or a list that grows without pages?
- Is anything left that isn't used, or done in another way than the rest of the app?

Then `art check` (the format, `go vet` and every test), once more after the last change.

## 6. Tell what you did

- What the person can do now, and where to click to try it.
- What you chose for them, what you couldn't check, and what is left of the plan.
- Never say something works that you haven't seen working.

## Ask before you

- **delete or overwrite data**: roll back a migration, delete a database or an upload, or run a `DELETE` or `UPDATE` by
  hand. Take a copy first (`sqlite3 app.db ".backup copy.db"`), also after a yes;
- **add a library**, an outside service or anything that costs money. Look in Going and Go's standard library first;
- **add a new top-level folder or a new kind of layer**;
- **delete a test, or make it check less**, to get it green;
- **commit, push or deploy**, unless you were asked to;
- **send personal data somewhere new**: a new service, new data to one that is used already, or new personal data the
  app collects. Say what is sent, to whom and why. It can need an agreement or a text to the users.

## When something doesn't work

1. Make it happen yourself, the same way. If you can't, say so and ask what was done.
2. **Read the error before you guess.** With `APP_DEBUG=true` a page shows what went wrong, the app's log goes to the
   terminal it runs in (`LOG_LEVEL=debug` shows every query), and errors in JavaScript are in the browser's console. The
   tables as they are: `sqlite3 app.db .schema`; as they should be: the migrations, and `art migrate:status`.
3. Find the cause, not only the place it shows. Look for the same fault elsewhere.
4. Write a test that fails because of it, then fix it, one change at a time.
5. When two attempts haven't helped, take them back and look again from the start. Never hide an error to get on.

## Remember decisions

The next conversation knows only what is written down. Write a rule in the app's own skill when the person

- says "remember", "always" or "never";
- corrects the same thing a second time;
- decides something the code doesn't show, or shows without the reason: a word, a role, an exception, a service.

Write it as one or two lines that say what to do and why, in the section where it belongs, and tell the person that you
did. Change the old rule instead of adding one against it. What the code already shows isn't a rule, and what every
Going app should do belongs in Going's general skills: suggest it there.
