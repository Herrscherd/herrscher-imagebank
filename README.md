# herrscher-imagebank

**The image bank connector of herrscher, on [imagebank](https://github.com/Akayashuu/imagebank).**
It gives the `images` family of herrscher its kind and its operations, and
declares the Images screen of the desktop client. herrscher does the rest: the
verbs, the self tools, the access of each agent, the proposals and the local
files.

Category: connector. Port: `contracts.Connector`. Family: `images`.

## Setup

The bank runs on the same machine as the daemon, as the same user, since its
socket is open to its owner only:

```sh
imagebank serve
herrscher images add sprites --kind imagebank --agents write
```

| Setting | Meaning | Left out |
|---|---|---|
| `socket` | absolute path of the socket of the bank | `imagebank.sock` in `$IMAGEBANK_DATA`, else in `$XDG_DATA_HOME/imagebank`, else in `~/.local/share/imagebank` |
| `owner` | name the history records for your own changes | `owner` |

The kind has no sign in and no secret.

## Operations

A lot is a collection of a project, written `project/collection`.

| Operation | Effect | What it does |
|---|---|---|
| `overview` | read | counts the images by lot, verdict and generator |
| `search` | read | lists the images that match every filter, by pages of 1 to 500 |
| `show` | read | one image, its history, and up to 12 images of the project with the same prompt |
| `content` | read | the bytes of an image in base64, for a screen; refused above 11 MiB |
| `fetch` | read | writes an image to a local file, for an agent to look at; 32 MiB at most |
| `annotate` | write | changes the verdict, the rating, the note or a tag of one image |
| `store` | write | adds a local file to a lot, with how it was made |
| `triage` | write, proposable | gives a verdict, a reason and tags to up to 500 images of a lot |

Some operations read a whole selection: `overview` the bank, `triage` its lot,
`search` with `--find`, `--source hand-made` or `--order oldest` what its filters
hold, `show` and `annotate` the images of the project that mention the start of
its prompt. Above 50,000 images they fail with `ErrBankTooLarge` and never give
a partial answer. `annotate` has written its change by then, and says so with
`ErrWrittenUnread`.

`triage` checks every change against the rules of the bank before it writes the
first one. The bank has no transaction over several images, so a triage that
stops halfway, on a bank that goes away for instance, fails with
`PartialTriageError`: it gives the cause and how many images the bank confirmed.
Applying the same triage again finishes it, and puts back the verdicts of the
triage on images judged otherwise in between.

A reason becomes the note of an image only when that image has none. `triage`
reads the image again just before it writes a reason, but the bank cannot write a
note on the condition that there is none: a note written in the instant between
the two is replaced, and stays in the history. The `summary` and the `steps` are
for whoever decides on a proposed triage: herrscher keeps them with the proposal
and shows them, and the bank never receives them.

A page of `search` ends with `next`, the place where it stopped, and `--after`
takes it to give the page that follows. An image added, or taken out of the
filter by a verdict, between two pages neither repeats nor hides another one. Only
the first page gives `total`. A later page that ends exactly with the last image
still gives a `next`, and the page it leads to is empty. When a page would weigh
more than 64 MiB, it comes back with fewer images than asked, and a `next`.

## Who the history names

| Caller | Name in the history |
|---|---|
| you, from the shell or a client | the `owner` setting |
| a session named `pixel` | `agent:pixel` |
| you, applying a triage with `--author pixel` | `agent:pixel` |
| you, keeping a proposal with `images keep` | the `owner` setting |

Only you give `--author`: herrscher refuses it from a session, in a call as in a
proposal, so the writes of a session always carry its own name. An image
that a session stores with a generator also keeps the name of that session, in
the options of its generation.

## Access

The `folders` of an instance narrow the writes, since each write names its lot.
They do not narrow the reads: an agent that may read a bank reads all of it. Use
a second bank, served on its own socket, for images an agent must not see.

## Development

`scripts/check.sh` is the local quality gate. It needs Go 1.27 and runs the
checks of the `book` job of the continuous integration. The `windows` job, which
runs the tests on Windows, has no local equivalent.
