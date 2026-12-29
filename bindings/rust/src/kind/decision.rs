//! Decisions and their reasons as typed handles, the twin of Go's
//! `policy.NewDecision`: a kind declares them, and a host reads a result
//! through them, getting a typed payload back instead of a bag of JSON.

use serde::de::DeserializeOwned;
use serde_json::Value;

use super::is_plain_ident;
use super::ty::Type;
use crate::error::Error;
use crate::types::EvalResult;

/// How a kind's results read, which [`crate::Kind::compile`] attaches to each
/// result so a decision handle can tell a single outcome from a collection.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct ResultShape {
    pub collect: bool,
    /// A collecting kind with precedence: its outcome is the top rank.
    pub ranked: bool,
}

/// Among the reasons of [`Decision::new`], makes the decision open: a policy
/// may construct it with the declared reasons or with any other name,
/// `reason: no_rule_matched | any` in a kind file.
///
/// ```
/// use sigil::kind::{ANY_REASON, Decision};
///
/// let route = Decision::new("route", ["no_rule_matched", ANY_REASON]);
/// assert!(route.is_open());
/// assert_eq!(route.reasons(), ["no_rule_matched"]);
/// ```
///
/// `any` is a keyword of the language, so no reason can be called that.
pub const ANY_REASON: &str = "any";

/// A decision: its name, its reasons and its payload fields. Declare one with
/// [`Decision::new`].
///
/// ```
/// use serde_json::json;
/// use sigil::kind::{Decision, Type};
///
/// let notify = Decision::new("notify", ["routine", "unrouted"]).field_default("channel", Type::string(), json!("#alerts"));
/// assert_eq!(notify.reason("unrouted").to_string(), "notify.unrouted");
/// ```
#[derive(Debug, Clone, PartialEq)]
pub struct Decision {
    pub(crate) name: String,
    pub(crate) reasons: Vec<String>,
    /// Declared with [`ANY_REASON`]: a policy may give a reason of its own.
    pub(crate) open: bool,
    pub(crate) fields: Vec<Field>,
}

/// A payload field of a decision: a type, and optionally its default, which
/// the field takes when a rule leaves it out and which the kind's default and
/// conflict decisions take for every field.
#[derive(Debug, Clone, PartialEq)]
pub struct Field {
    pub name: String,
    pub ty: Type,
    pub default: Option<Value>,
}

/// A reason of one decision, `approve.release_manager` in a kind file: what a
/// kind ranks, picks as its default, or marks exclusive, and what a host
/// checks a result for.
#[derive(Debug, Clone, PartialEq, Eq, Hash)]
pub struct Outcome {
    pub(crate) decision: String,
    pub(crate) reason: String,
}

/// One entry of an outcome, with its payload typed.
#[derive(Debug, Clone, PartialEq)]
pub struct Matched<P> {
    pub payload: P,
    pub reason: String,
    /// The policy whose rule produced it; `None` for the default.
    pub policy: Option<String>,
    /// The rule's position, `file:line:column`; `None` for the default.
    pub position: Option<String>,
}

/// What `exclusive` can name: a whole decision, or one of its reasons.
#[derive(Debug, Clone, PartialEq)]
pub enum OutcomeRef {
    Decision(String),
    Reason(Outcome),
}

impl Decision {
    /// A decision with its reasons, in declaration order. A rule names one of
    /// them, and any other name is a compile error.
    ///
    /// With [`ANY_REASON`] among the reasons, wherever it stands, the decision
    /// is open: a policy may also construct it with a reason of its own, and
    /// using a reason is what declares it. The reasons listed next to it are
    /// still declared, and only they can be ranked, made the default or the
    /// conflict outcome, or named in an exclusive set.
    ///
    /// ```
    /// use sigil::kind::{ANY_REASON, Decision, Type};
    ///
    /// let block = Decision::new("block", [ANY_REASON]);
    /// let route = Decision::new("route", ["pinned", "no_rule_matched", ANY_REASON]).field("target", Type::string());
    /// assert!(block.is_open() && block.reasons().is_empty());
    /// assert_eq!(route.reasons(), ["pinned", "no_rule_matched"]);
    /// ```
    pub fn new<R: Into<String>>(name: impl Into<String>, reasons: impl IntoIterator<Item = R>) -> Self {
        let mut open = false;
        let reasons = reasons
            .into_iter()
            .map(Into::into)
            .filter(|r| {
                let any = r == ANY_REASON;
                open |= any;
                !any
            })
            .collect();
        Self { name: name.into(), reasons, open, fields: Vec::new() }
    }

    /// A payload field without a default: every rule must give it.
    pub fn field(mut self, name: impl Into<String>, ty: Type) -> Self {
        self.fields.push(Field { name: name.into(), ty, default: None });
        self
    }

    /// A payload field with a default, given as the JSON value a host would
    /// pass for its type.
    pub fn field_default(mut self, name: impl Into<String>, ty: Type, default: Value) -> Self {
        self.fields.push(Field { name: name.into(), ty, default: Some(default) });
        self
    }

    pub fn name(&self) -> &str {
        &self.name
    }

    /// The reasons the decision declares, in declaration order, without
    /// [`ANY_REASON`].
    pub fn reasons(&self) -> &[String] {
        &self.reasons
    }

    /// Whether the decision was declared with [`ANY_REASON`], so that policies
    /// may construct it with reasons it doesn't declare.
    pub fn is_open(&self) -> bool {
        self.open
    }

    pub fn fields(&self) -> &[Field] {
        &self.fields
    }

    /// One of the decision's declared reasons, as a handle. That holds for an
    /// open decision too: [`Decision::open_reason`] names a reason a policy
    /// declares.
    ///
    /// # Panics
    ///
    /// For a reason the decision doesn't declare, with a did-you-mean: a kind
    /// is defined once at startup, where a typo should stop the program. Use
    /// [`Decision::try_reason`] to handle it.
    #[track_caller]
    pub fn reason(&self, name: &str) -> Outcome {
        match self.try_reason(name) {
            Ok(outcome) => outcome,
            Err(err) => panic!("{err}"),
        }
    }

    /// [`Decision::reason`] that reports an undeclared reason.
    pub fn try_reason(&self, name: &str) -> Result<Outcome, Error> {
        if !self.reasons.iter().any(|r| r == name) {
            return Err(Error::sigil(
                format!("decision {} has no reason {name:?}", self.name),
                format!("{}{}", did_you_mean(name, &self.reasons), self.declares()),
            ));
        }
        Ok(Outcome { decision: self.name.clone(), reason: name.to_string() })
    }

    /// A reason of an open decision that the decision doesn't have to declare,
    /// as a handle: one a policy declares by using it. It's for code that
    /// knows a policy's reasons, such as a test that checks a result with
    /// [`Outcome::is`].
    ///
    /// Nothing checks the name against a list, so a misspelled one compiles
    /// into a comparison no result satisfies. Prefer [`Decision::reason`] for
    /// the reasons the decision declares. A kind names only declared reasons:
    /// [`crate::KindBuilder::build`] rejects the handle of an undeclared one
    /// as the default, the conflict outcome, in a reason ranking and in an
    /// exclusive set.
    ///
    /// ```
    /// use sigil::kind::{ANY_REASON, Decision};
    ///
    /// let route = Decision::new("route", ["no_rule_matched", ANY_REASON]);
    /// assert_eq!(route.open_reason("fill_bedrock_quota").to_string(), "route.fill_bedrock_quota");
    /// ```
    ///
    /// # Panics
    ///
    /// When the decision isn't open, and when the name isn't a plain
    /// identifier, which is all a policy can write. Use
    /// [`Decision::try_open_reason`] to handle it.
    #[track_caller]
    pub fn open_reason(&self, name: &str) -> Outcome {
        match self.try_open_reason(name) {
            Ok(outcome) => outcome,
            Err(err) => panic!("{err}"),
        }
    }

    /// [`Decision::open_reason`] that reports a closed decision, or a name
    /// that can't be a reason.
    pub fn try_open_reason(&self, name: &str) -> Result<Outcome, Error> {
        if !self.open {
            return Err(Error::sigil(
                format!("decision {} isn't open, so it has no reason beyond the ones it declares", self.name),
                "declare it with ANY_REASON, or use reason",
            ));
        }
        if !is_plain_ident(name) {
            return Err(Error::sigil(
                format!("decision {}: {name:?} can't be a reason", self.name),
                "a reason is a plain identifier, not a keyword",
            ));
        }
        Ok(Outcome { decision: self.name.clone(), reason: name.to_string() })
    }

    /// The reason list as a kind file writes it after `reason:`: `a | b`,
    /// `a | any` or `any`.
    pub(crate) fn reason_list(&self) -> String {
        let mut list: Vec<&str> = self.reasons.iter().map(String::as_str).collect();
        if self.open {
            list.push(ANY_REASON);
        }
        list.join(" | ")
    }

    /// Which reasons a handle can name, for the help of an error about one.
    fn declares(&self) -> String {
        match (self.open, self.reasons.is_empty()) {
            (false, _) => format!("{} declares: {}", self.name, self.reasons.join(", ")),
            (true, true) => format!("{} declares none; open_reason names a reason a policy declares", self.name),
            (true, false) => {
                format!("{} declares: {}; open_reason names a reason a policy declares", self.name, self.reasons.join(", "))
            }
        }
    }

    /// The help for a reason the kind itself names without declaring it on an
    /// open decision: the reason list with this one added.
    pub(crate) fn undeclared(&self, reason: &str) -> String {
        let mut list: Vec<&str> = self.reasons.iter().map(String::as_str).collect();
        if is_plain_ident(reason) {
            list.push(reason);
        }
        list.push(ANY_REASON);
        format!("a kind names only the reasons it declares; declare it, like `reason: {}`", list.join(" | "))
    }

    /// The payload, when the result's outcome is exactly one entry of this
    /// decision, and `None` otherwise. A failed evaluation's result holds the
    /// kind's fallback, so check `error` first. Fails on the result of a
    /// collecting kind without precedence; use [`Decision::match_all`] there.
    pub fn matches<P: DeserializeOwned>(&self, res: &EvalResult) -> Result<Option<P>, Error> {
        single(res, "matches")?;
        match res.outcome.as_slice() {
            [entry] if entry.decision == self.name => Ok(Some(payload(&self.name, entry.payload.as_ref())?)),
            _ => Ok(None),
        }
    }

    /// Every entry of this decision in the result's outcome, in outcome order:
    /// how a collecting kind, which can grant a decision more than once, is read.
    pub fn match_all<P: DeserializeOwned>(&self, res: &EvalResult) -> Result<Vec<Matched<P>>, Error> {
        res.outcome
            .iter()
            .filter(|e| e.decision == self.name)
            .map(|e| {
                Ok(Matched {
                    payload: payload(&self.name, e.payload.as_ref())?,
                    reason: e.reason.clone(),
                    policy: e.policy.clone(),
                    position: e.position.clone(),
                })
            })
            .collect()
    }
}

impl Outcome {
    /// A handle by names, checked when the kind builds: use [`Decision::reason`] where
    /// the decision is at hand.
    pub fn new(decision: impl Into<String>, reason: impl Into<String>) -> Self {
        Self { decision: decision.into(), reason: reason.into() }
    }

    pub fn decision(&self) -> &str {
        &self.decision
    }

    pub fn reason(&self) -> &str {
        &self.reason
    }

    /// Whether the result's outcome is exactly one entry, of this decision
    /// with this reason. A failed evaluation's result holds the kind's
    /// fallback, so check `error` first. Fails on the result of a collecting
    /// kind without precedence, whose outcome has no single entry to compare.
    pub fn is(&self, res: &EvalResult) -> Result<bool, Error> {
        single(res, "is")?;
        Ok(matches!(res.outcome.as_slice(), [e] if e.decision == self.decision && e.reason == self.reason))
    }
}

impl std::fmt::Display for Outcome {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "{}.{}", self.decision, self.reason)
    }
}

impl From<&Decision> for OutcomeRef {
    fn from(d: &Decision) -> Self {
        OutcomeRef::Decision(d.name.clone())
    }
}

impl From<Outcome> for OutcomeRef {
    fn from(o: Outcome) -> Self {
        OutcomeRef::Reason(o)
    }
}

fn payload<P: DeserializeOwned>(decision: &str, payload: Option<&serde_json::Map<String, Value>>) -> Result<P, Error> {
    let value = Value::Object(payload.cloned().unwrap_or_default());
    serde_json::from_value(value).map_err(|err| {
        Error::sigil(
            format!("the payload of decision {decision} doesn't fit the type asked for: {err}"),
            "give the type the decision's fields, with the same names and types; a duration or timestamp is a String",
        )
    })
}

/// Fails for a result whose outcome isn't one decision: a collecting kind
/// without precedence's. Without the kind's mark, `collect` alone says so.
fn single(res: &EvalResult, method: &str) -> Result<(), Error> {
    let unranked = match res.shape {
        Some(shape) => shape.collect && !shape.ranked,
        None => res.collect,
    };
    if unranked {
        return Err(Error::sigil(
            format!("{method} on a collecting kind's result, which has no single outcome; read it with match_all"),
            "a collecting kind applies every decision that fired; with precedence, the top rank reads with matches",
        ));
    }
    Ok(())
}

/// A did-you-mean for a misspelled name, or nothing.
pub(crate) fn did_you_mean(name: &str, names: &[String]) -> String {
    let mut best: Option<&String> = None;
    let mut best_distance = (name.chars().count() / 3).max(2) + 1;
    for candidate in names {
        let d = distance(name, candidate);
        if d < best_distance {
            best = Some(candidate);
            best_distance = d;
        }
    }
    best.map_or_else(String::new, |b| format!("did you mean {b:?}? "))
}

fn distance(a: &str, b: &str) -> usize {
    let a: Vec<char> = a.chars().collect();
    let b: Vec<char> = b.chars().collect();
    let mut row: Vec<usize> = (0..=b.len()).collect();
    for i in 1..=a.len() {
        let mut prev = row[0];
        row[0] = i;
        for j in 1..=b.len() {
            let cur = row[j];
            row[j] = (cur + 1).min(row[j - 1] + 1).min(prev + usize::from(a[i - 1] != b[j - 1]));
            prev = cur;
        }
    }
    row[b.len()]
}

#[cfg(test)]
mod tests {
    use super::*;
    use rstest::rstest;

    #[rstest]
    #[case("unroutd", &["routine", "unrouted"], "did you mean \"unrouted\"? ")]
    #[case("zzzzzz", &["routine", "unrouted"], "")]
    #[case("a", &["b"], "did you mean \"b\"? ")]
    #[case("", &[], "")]
    fn suggests_the_near_miss(#[case] name: &str, #[case] names: &[&str], #[case] want: &str) {
        let names: Vec<String> = names.iter().map(|s| (*s).to_string()).collect();
        assert_eq!(did_you_mean(name, &names), want);
    }

    #[rstest]
    #[case("", "", 0)]
    #[case("kitten", "sitting", 3)]
    #[case("same", "same", 0)]
    #[case("ä", "a", 1)]
    fn measures_edit_distance(#[case] a: &str, #[case] b: &str, #[case] want: usize) {
        assert_eq!(distance(a, b), want);
    }

    fn result(outcome: Vec<(&str, &str)>, collect: bool, shape: Option<ResultShape>) -> EvalResult {
        let entry = |d: &str, r: &str| crate::types::EvalEntry {
            payload: Some(serde_json::json!({"n": 1}).as_object().unwrap().clone()),
            decision: d.into(),
            reason: r.into(),
            policy: Some("p".into()),
            position: Some("f:1:1".into()),
            chain: vec![],
            conditions: vec![],
            outcome: true,
        };
        EvalResult {
            payload: None,
            error: None,
            policy: "p".into(),
            decision: None,
            reason: None,
            outcome: outcome.iter().map(|(d, r)| entry(d, r)).collect(),
            trace: vec![],
            collect,
            shape,
        }
    }

    #[derive(serde::Deserialize, PartialEq, Debug)]
    struct N {
        n: u32,
    }

    #[test]
    fn matches_needs_exactly_one_entry_of_the_decision() {
        let d = Decision::new("d", ["a", "b"]);
        let one = result(vec![("d", "a")], false, None);
        assert_eq!(d.matches::<N>(&one).unwrap(), Some(N { n: 1 }));
        assert!(d.reason("a").is(&one).unwrap());
        assert!(!d.reason("b").is(&one).unwrap());
        let other = result(vec![("e", "a")], false, None);
        assert_eq!(d.matches::<N>(&other).unwrap(), None);
        let two = result(vec![("d", "a"), ("d", "b")], false, Some(ResultShape { collect: true, ranked: true }));
        assert_eq!(d.matches::<N>(&two).unwrap(), None);
        assert!(!d.reason("a").is(&two).unwrap());
        assert_eq!(d.match_all::<N>(&two).unwrap().len(), 2);
        assert!(d.match_all::<N>(&result(vec![], false, None)).unwrap().is_empty());
    }

    #[rstest]
    #[case(None, true, true)]
    #[case(None, false, false)]
    #[case(Some(ResultShape { collect: true, ranked: false }), false, true)]
    #[case(Some(ResultShape { collect: true, ranked: true }), true, false)]
    #[case(Some(ResultShape { collect: false, ranked: false }), true, false)]
    fn a_collecting_result_without_precedence_has_no_single_outcome(
        #[case] shape: Option<ResultShape>,
        #[case] collect: bool,
        #[case] refuses: bool,
    ) {
        let d = Decision::new("d", ["a"]);
        let res = result(vec![("d", "a")], collect, shape);
        assert_eq!(d.matches::<N>(&res).is_err(), refuses);
        assert_eq!(d.reason("a").is(&res).is_err(), refuses);
        assert!(d.match_all::<N>(&res).is_ok());
    }

    #[test]
    fn handles_print_as_the_kind_file_writes_them() {
        let d = Decision::new("page", ["sustained"]);
        assert_eq!(d.reason("sustained").to_string(), "page.sustained");
        assert_eq!((d.reason("sustained").decision(), d.reason("sustained").reason()), ("page", "sustained"));
        assert_eq!(OutcomeRef::from(&d), OutcomeRef::Decision("page".into()));
    }
}
