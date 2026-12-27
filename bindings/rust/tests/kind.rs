//! The kind builder against Go: `schema()` is byte for byte what Go's
//! `Kind.Schema` writes for the same kind (the generator is the one the
//! TypeScript tests use), and what the example services' Go hosts exported.

mod common;
mod kinds;

use std::collections::BTreeMap;
use std::fs;
use std::process::Command;

use rstest::rstest;

#[rstest]
#[case::deploy_approval(kinds::deploy_approval(), "deploy_approval.sigil")]
#[case::access_grant(kinds::access_grant(), "access_grant.sigil")]
fn schema_equals_the_kind_file_the_go_host_exported(#[case] kind: sigil::Kind, #[case] file: &str) {
    let exported = fs::read_to_string(common::deploy_gates().join(file)).unwrap();
    assert_eq!(kind.schema(), exported);
}

#[test]
fn schema_equals_gos_kind_schema_for_the_same_kind() {
    let run = Command::new("go")
        .args(["run", "./bindings/typescript/test/testdata/gokinds"])
        .current_dir(common::root())
        .output()
        .expect("running go");
    assert!(run.status.success(), "go run gokinds failed:\n{}", String::from_utf8_lossy(&run.stderr));
    let golden: BTreeMap<String, String> = serde_json::from_slice(&run.stdout).unwrap();
    for (name, kind) in [
        ("AlertRouting", kinds::alert_routing()),
        ("Everything", kinds::everything()),
        ("Collecting", kinds::collecting()),
        ("Minimal", kinds::minimal()),
        ("Routing", kinds::routing()),
    ] {
        let want = golden.get(name).unwrap_or_else(|| panic!("gokinds printed no {name}"));
        assert_eq!(kind.schema(), want, "kind {name}");
    }
}

#[test]
fn schema_prints_any_last_in_an_open_reason_list() {
    let schema = kinds::routing().schema().to_string();
    for want in [
        "decision block {\n  reason: any\n}\n",
        "decision route {\n  reason: pinned | no_rule_matched | any\n  target: string = \"default\"\n}\n",
        "precedence route: pinned > no_rule_matched\n",
        "exclusive block, route.pinned\n",
        "default route(reason: no_rule_matched)\n",
    ] {
        assert!(schema.contains(want), "{schema}");
    }
    // ANY_REASON opens the decision wherever it stands, and prints last.
    let route = sigil::Decision::new("route", [sigil::ANY_REASON, "pinned"]);
    let kind = sigil::Kind::builder("K").version(1).decisions([&route]).default_outcome(route.reason("pinned")).build().unwrap();
    assert!(kind.schema().contains("  reason: pinned | any\n"), "{}", kind.schema());
}

mod with_the_engine {
    use super::*;
    use common::{deploy_gates, err_of, inputs, json, sigil, sigil_files};
    use serde::Deserialize;
    use sigil::{CompileOptions, KindCompileOptions, SourceFile};

    #[rstest]
    #[case::alert_routing(kinds::alert_routing())]
    #[case::deploy_approval(kinds::deploy_approval())]
    #[case::access_grant(kinds::access_grant())]
    #[case::everything(kinds::everything())]
    #[case::collecting(kinds::collecting())]
    #[case::minimal(kinds::minimal())]
    #[case::routing(kinds::routing())]
    fn the_engine_accepts_the_kind_file(#[case] kind: sigil::Kind) {
        assert_eq!(kind.check(&sigil()).unwrap(), []);
    }

    #[test]
    fn the_schema_of_an_open_decision_is_in_canonical_style() {
        let kind = kinds::routing();
        assert_eq!(sigil().format(kind.schema(), &sigil::FormatOptions::default()).unwrap(), kind.schema());
    }

    #[derive(Deserialize, PartialEq, Debug)]
    struct Target {
        target: String,
    }

    const ROUTES: &str = "policy routes: Routing@1

when model == \"banned\" {
  block(reason: must_not_be_served)
}

when pinned {
  route(reason: pinned, target: \"azure\")
}

when model == \"sol\" {
  route(reason: fill_bedrock_quota, target: \"bedrock\")
}
";

    fn routes(s: &sigil::Sigil) -> sigil::Policy {
        kinds::routing().compile(s, &[SourceFile::new("routes.sigil", ROUTES)], compile_options("routes")).unwrap()
    }

    #[test]
    fn a_policy_declares_a_reason_of_an_open_decision_by_using_it() {
        let s = sigil();
        let (block, route) = kinds::routing_decisions();
        let policy = routes(&s);

        let result = policy.eval(&serde_json::json!({"model": "sol", "pinned": false})).unwrap();
        assert!(result.error.is_none(), "{:?}", result.error);
        assert_eq!((result.decision.as_deref(), result.reason.as_deref()), (Some("route"), Some("fill_bedrock_quota")));
        assert_eq!(route.matches::<Target>(&result).unwrap(), Some(Target { target: "bedrock".into() }));
        assert!(route.open_reason("fill_bedrock_quota").is(&result).unwrap());
        assert!(!route.open_reason("fill_azure_quota").is(&result).unwrap());
        assert!(!route.reason("pinned").is(&result).unwrap());
        let all = route.match_all::<Target>(&result).unwrap();
        assert_eq!(all.iter().map(|m| m.reason.as_str()).collect::<Vec<_>>(), ["fill_bedrock_quota"]);

        // A decision that declares no reason of its own.
        let result = policy.eval(&serde_json::json!({"model": "banned", "pinned": false})).unwrap();
        assert!(result.error.is_none(), "{:?}", result.error);
        assert_eq!(result.reason.as_deref(), Some("must_not_be_served"));
        assert!(block.open_reason("must_not_be_served").is(&result).unwrap());
        assert_eq!(route.matches::<Target>(&result).unwrap(), None);
    }

    #[test]
    fn a_declared_reason_outranks_one_a_policy_declares_and_the_default_names_a_declared_one() {
        let s = sigil();
        let (_, route) = kinds::routing_decisions();
        let policy = routes(&s);

        let result = policy.eval(&serde_json::json!({"model": "sol", "pinned": true})).unwrap();
        assert!(result.error.is_none(), "{:?}", result.error);
        assert!(route.reason("pinned").is(&result).unwrap());
        assert_eq!(route.matches::<Target>(&result).unwrap(), Some(Target { target: "azure".into() }));

        let result = policy.eval(&serde_json::json!({"model": "other", "pinned": false})).unwrap();
        assert!(result.error.is_none(), "{:?}", result.error);
        assert!(route.reason("no_rule_matched").is(&result).unwrap());
        assert_eq!(route.matches::<Target>(&result).unwrap(), Some(Target { target: "default".into() }));
    }

    #[test]
    fn a_closed_decision_still_refuses_a_reason_it_doesnt_declare() {
        let ok = sigil::Decision::new("ok", ["yes"]);
        let kind = sigil::Kind::builder("Closed").version(1).decisions([&ok]).default_outcome(ok.reason("yes")).build().unwrap();
        let source = "policy p: Closed@1\n\nwhen true {\n  ok(reason: made_up)\n}\n";
        let err = err_of(kind.compile(&sigil(), &[SourceFile::new("p.sigil", source)], compile_options("p")));
        assert!(err.to_string().contains("made_up"), "{err}");
    }

    #[test]
    fn no_keyword_of_the_language_is_a_reason_a_policy_can_declare() {
        let token = fs::read_to_string(common::root().join("internal/token/token.go")).unwrap();
        let keywords: Vec<&str> = token
            .lines()
            .filter_map(|l| l.trim().strip_prefix("Kw")?.split_once(':')?.1.trim().strip_prefix('"')?.strip_suffix("\","))
            .collect();
        assert!(keywords.contains(&"any") && keywords.len() > 30, "{keywords:?}");
        let (block, _) = kinds::routing_decisions();
        for keyword in keywords {
            let err = block.try_open_reason(keyword).unwrap_err();
            assert!(err.to_string().contains("can't be a reason"), "{keyword}: {err}");
        }
    }

    #[derive(Deserialize, PartialEq, Debug)]
    struct Bake {
        bake: String,
    }

    fn compile_options(policy: &str) -> KindCompileOptions {
        KindCompileOptions { compile: CompileOptions { policy: Some(policy.into()), ..Default::default() }, kind_file: None }
    }

    #[test]
    fn compile_uses_the_kinds_host_functions_and_reads_typed_results() {
        let s = sigil();
        let kind = kinds::deploy_approval();
        let (deny, _, approve) = kinds::deploy_decisions();
        let policy = kind.compile(&s, &sigil_files(&deploy_gates()), compile_options("payments.production")).unwrap();
        let result = policy.eval(&json(&deploy_gates().join("teams/payments/testdata/sre.json"))).unwrap();
        assert!(result.error.is_none(), "{:?}", result.error);
        assert_eq!(approve.matches::<Bake>(&result).unwrap(), Some(Bake { bake: "15m".into() }));
        assert!(approve.reason("payments_sre").is(&result).unwrap());
        assert!(!approve.reason("release_manager").is(&result).unwrap());
        assert_eq!(deny.matches::<serde_json::Value>(&result).unwrap(), None);
    }

    #[test]
    fn compile_adds_the_kind_file_when_the_files_dont_hold_it() {
        let s = sigil();
        let kind = kinds::deploy_approval();
        let all = sigil_files(&deploy_gates());
        let docs: Vec<SourceFile> =
            all.iter().filter(|f| f.path.starts_with("platform/deploy/") || f.path.starts_with("teams/")).cloned().collect();
        let a = kind.compile(&s, &docs, compile_options("payments.production")).unwrap();
        let b = kind.compile(&s, &all, compile_options("payments.production")).unwrap();
        let input = json(&deploy_gates().join("teams/payments/testdata/sre.json"));
        assert_eq!(a.eval(&input).unwrap(), b.eval(&input).unwrap());
    }

    #[test]
    fn compile_fails_on_a_stale_kind_file_and_takes_a_path_for_the_one_it_adds() {
        let s = sigil();
        let kind = kinds::deploy_approval();
        let mut all = sigil_files(&deploy_gates());
        let stale = all.iter_mut().find(|f| f.path == "deploy_approval.sigil").unwrap();
        stale.source = stale.source.replace("= 1h", "= 2h");
        let err = err_of(kind.compile(&s, &all, compile_options("payments.production")));
        assert!(err.to_string().contains("declares kind DeployApproval, but not as this program defines it"), "{err}");

        let docs: Vec<SourceFile> = sigil_files(&deploy_gates())
            .into_iter()
            .filter(|f| f.path.starts_with("platform/deploy/") || f.path.starts_with("teams/"))
            .collect();
        let options = KindCompileOptions { kind_file: Some("kinds/deploy.sigil".into()), ..compile_options("payments.production") };
        assert!(kind.compile(&s, &docs, options).is_ok());
    }

    #[test]
    fn a_collecting_kind_without_precedence_reads_with_match_all_and_refuses_matches() {
        let s = sigil();
        let kind = kinds::access_grant();
        let files: Vec<SourceFile> = sigil_files(&deploy_gates())
            .into_iter()
            .filter(|f| f.path.starts_with("platform/access/") || f.path.starts_with("access/"))
            .collect();
        let policy = kind.compile(&s, &files, compile_options("access.main")).unwrap();
        let (path, input) = inputs("access/testdata").into_iter().find(|(p, _)| p == "access/testdata/sre.json").unwrap();
        let result = policy.eval(&input).unwrap();
        assert!(result.error.is_none(), "{path}: {:?}", result.error);
        assert!(result.collect);
        let decisions = kinds::access_decisions();
        let granted: usize = decisions.iter().map(|d| d.match_all::<serde_json::Value>(&result).unwrap().len()).sum();
        assert_eq!(granted, result.outcome.len());
        assert!(granted > 0);
        let any = &decisions[1];
        let err = err_of(any.matches::<serde_json::Value>(&result));
        assert!(err.to_string().contains("match_all"), "{err}");
        let err = err_of(any.reason("oncall").is(&result));
        assert!(err.to_string().contains("collecting kind"), "{err}");
        for m in decisions.iter().flat_map(|d| d.match_all::<serde_json::Value>(&result).unwrap()) {
            assert!(m.policy.is_some());
        }
    }

    #[test]
    fn a_payload_that_doesnt_fit_the_type_asked_for_says_which_decision() {
        let s = sigil();
        let (_, _, approve) = kinds::deploy_decisions();
        let policy = kinds::deploy_approval().compile(&s, &sigil_files(&deploy_gates()), compile_options("payments.production")).unwrap();
        let result = policy.eval(&json(&deploy_gates().join("teams/payments/testdata/sre.json"))).unwrap();
        #[derive(Deserialize, Debug)]
        struct Wrong {
            #[allow(dead_code)]
            bake: u32,
        }
        let err = err_of(approve.matches::<Wrong>(&result));
        assert!(err.to_string().contains("payload of decision approve"), "{err}");
    }
}

mod builder_problems {
    use super::*;
    use serde_json::json;
    use sigil::{ANY_REASON, Decision, FnDecl, Kind, OutcomeRef, Type};

    fn ok() -> Decision {
        Decision::new("ok", ["yes"])
    }

    fn route() -> Decision {
        Decision::new("route", ["pinned", "no_rule_matched", ANY_REASON])
    }

    fn base(ok: &Decision) -> sigil::KindBuilder {
        Kind::builder("K").version(1).input("who", Type::string()).decisions([ok]).default_outcome(ok.reason("yes"))
    }

    fn problems(result: Result<Kind, sigil::Error>) -> String {
        match result {
            Ok(_) => panic!("the kind built"),
            Err(e) => e.to_string(),
        }
    }

    #[test]
    fn a_sound_kind_builds() {
        let ok = ok();
        assert!(base(&ok).build().is_ok());
    }

    #[rstest]
    #[case::version_zero(|ok: &Decision| Kind::builder("K").input("who", Type::string()).decisions([ok]).default_outcome(ok.reason("yes")), "version 0 isn't a whole number from 1")]
    #[case::accepts_above_version(|ok: &Decision| base(ok).accepts(2), "accepts 2 isn't from 1 to the version, 1")]
    #[case::bad_kind_name(|ok: &Decision| Kind::builder("1 K").version(1).decisions([ok]).default_outcome(ok.reason("yes")), "kind name \"1 K\" isn't an identifier")]
    #[case::no_default(|ok: &Decision| Kind::builder("K").version(1).decisions([ok]), "a `collect one` kind needs a default")]
    #[case::no_decisions(|_: &Decision| Kind::builder("K").version(1), "the kind declares no decisions")]
    #[case::duplicate_input(|ok: &Decision| base(ok).input("who", Type::int()), "input who is declared twice")]
    #[case::undeclared_default(|ok: &Decision| base(ok).default_outcome(sigil::Outcome::new("nope", "x")), "default nope.x: decision nope isn't one of the kind's")]
    #[case::default_without_payload_default(
        |_: &Decision| {
            let d = Decision::new("d", ["r"]).field("n", Type::int());
            Kind::builder("K").version(1).decisions([&d]).default_outcome(d.reason("r"))
        },
        "default d.r: payload field n has no default"
    )]
    #[case::conflict_in_collect_all(|ok: &Decision| Kind::builder("K").version(1).collect_all([ok]).conflict(ok.reason("yes")), "conflict is for a `collect one` kind")]
    #[case::optional_function_result(|ok: &Decision| base(ok).function("f", FnDecl::new([], Type::optional(Type::int()))), "function f: the result can't be optional")]
    #[case::two_types_one_name(
        |ok: &Decision| base(ok).input("a", Type::enumeration("E", ["x"])).input("b", Type::enumeration("E", ["y"])),
        "two different types are both named E"
    )]
    #[case::empty_enum(|ok: &Decision| base(ok).input("a", Type::enumeration("E", Vec::<String>::new())), "enum E declares no values")]
    #[case::bad_default_constant(
        |_: &Decision| {
            let d = Decision::new("d", ["r"]).field_default("n", Type::int(), json!("seven"));
            Kind::builder("K").version(1).decisions([&d]).default_outcome(d.reason("r"))
        },
        "decision d: field n: \"seven\" isn't a constant of type int"
    )]
    #[case::timestamp_default(
        |_: &Decision| {
            let d = Decision::new("d", ["r"]).field_default("t", Type::timestamp(), json!("2026-01-01T00:00:00Z"));
            Kind::builder("K").version(1).decisions([&d]).default_outcome(d.reason("r"))
        },
        "a timestamp field can't have a default"
    )]
    #[case::incomplete_reason_ranking(
        |_: &Decision| {
            let d = Decision::new("d", ["a", "b"]);
            Kind::builder("K").version(1).decisions([&d]).default_outcome(d.reason("a")).rank_outcomes([d.reason("a")])
        },
        "the reason ranking of d must name every reason of d once"
    )]
    #[case::short_exclusive_set(|ok: &Decision| base(ok).exclusive([OutcomeRef::from(ok)]), "an exclusive set names at least two outcomes")]
    #[case::partial_precedence(
        |_: &Decision| {
            let (a, b) = (Decision::new("a", ["r"]), Decision::new("b", ["r"]));
            Kind::builder("K").version(1).collect_all([&a, &b]).precedence([&a])
        },
        "precedence must list every decision of the kind once"
    )]
    #[case::closed_without_reasons(
        |_: &Decision| Kind::builder("K").version(1).collect_all([&Decision::new("deny", Vec::<String>::new())]),
        "decision deny declares no reasons"
    )]
    #[case::default_an_open_decision_doesnt_declare(
        |_: &Decision| {
            let block = Decision::new("block", [ANY_REASON]);
            Kind::builder("K").version(1).decisions([&block]).default_outcome(block.open_reason("no_rule_matched"))
        },
        "default block.no_rule_matched: decision block has no reason no_rule_matched (a kind names only the reasons it declares; declare it, like `reason: no_rule_matched | any`)"
    )]
    #[case::conflict_an_open_decision_doesnt_declare(
        |_: &Decision| {
            let route = route();
            Kind::builder("K")
                .version(1)
                .decisions([&route])
                .default_outcome(route.reason("no_rule_matched"))
                .conflict(route.open_reason("conflicting_rules"))
        },
        "conflict route.conflicting_rules: decision route has no reason conflicting_rules (a kind names only the reasons it declares; declare it, like `reason: pinned | no_rule_matched | conflicting_rules | any`)"
    )]
    #[case::ranking_a_reason_an_open_decision_doesnt_declare(
        |_: &Decision| {
            let route = route();
            Kind::builder("K")
                .version(1)
                .decisions([&route])
                .default_outcome(route.reason("no_rule_matched"))
                .rank_outcomes([route.reason("pinned"), route.open_reason("overflow"), route.reason("no_rule_matched")])
        },
        "reason ranking route: decision route has no reason overflow (a kind names only the reasons it declares; declare it, like `reason: pinned | no_rule_matched | overflow | any`; a reason a policy declares ranks below all of them)"
    )]
    #[case::incomplete_ranking_of_an_open_decision(
        |_: &Decision| {
            let route = route();
            Kind::builder("K").version(1).decisions([&route]).default_outcome(route.reason("pinned")).rank_outcomes([route.reason("pinned")])
        },
        "the reason ranking of route must name every reason of route once (route declares: pinned, no_rule_matched)"
    )]
    #[case::ranking_an_open_decision_without_reasons(
        |ok: &Decision| {
            let block = Decision::new("block", [ANY_REASON]);
            Kind::builder("K").version(1).decisions([&block, ok]).default_outcome(ok.reason("yes")).rank_reasons(&block)
        },
        "a reason ranking names no reasons"
    )]
    #[case::exclusive_a_reason_an_open_decision_doesnt_declare(
        |ok: &Decision| {
            let route = route();
            Kind::builder("K")
                .version(1)
                .decisions([ok, &route])
                .default_outcome(ok.reason("yes"))
                .exclusive([OutcomeRef::from(ok), OutcomeRef::from(route.open_reason("overflow"))])
        },
        "exclusive route.overflow: decision route has no reason overflow (a kind names only the reasons it declares; declare it, like `reason: pinned | no_rule_matched | overflow | any`)"
    )]
    #[case::default_that_cant_be_a_reason(
        |_: &Decision| {
            let block = Decision::new("block", [ANY_REASON]);
            Kind::builder("K").version(1).decisions([&block]).default_outcome(sigil::Outcome::new("block", "when"))
        },
        "default block.when: decision block has no reason when (a kind names only the reasons it declares; declare it, like `reason: any`)"
    )]
    #[case::default_a_closed_decision_doesnt_declare(
        |ok: &Decision| base(ok).default_outcome(sigil::Outcome::new("ok", "no")),
        "  default ok.no: decision ok has no reason no\n"
    )]
    fn a_broken_kind_fails_to_build_with_the_reason(#[case] build: fn(&Decision) -> sigil::KindBuilder, #[case] expected: &str) {
        let text = problems(build(&ok()).build());
        assert!(text.contains(expected), "{text}");
        assert!(text.starts_with("Kind::builder("), "{text}");
    }

    #[test]
    fn every_problem_is_listed_at_once() {
        let d = Decision::new("d", ["a", "a"]);
        let text = problems(Kind::builder("K").version(0).decisions([&d]).build());
        for expected in ["version 0", "declares reason a twice", "needs a default"] {
            assert!(text.contains(expected), "{text}");
        }
    }

    #[test]
    #[should_panic(expected = "did you mean \"unrouted\"")]
    fn an_undeclared_reason_panics_with_a_did_you_mean() {
        Decision::new("notify", ["routine", "unrouted"]).reason("unroutd");
    }

    #[test]
    fn an_open_decision_without_reasons_builds() {
        let block = Decision::new("block", [ANY_REASON]);
        let kind = Kind::builder("K").version(1).collect_all([&block]).build().unwrap();
        assert!(kind.schema().contains("decision block {\n  reason: any\n}\n"), "{}", kind.schema());
    }

    #[test]
    fn an_open_decision_lists_its_declared_reasons_without_any() {
        let (route, block) = (route(), Decision::new("block", [ANY_REASON]));
        assert!(route.is_open() && block.is_open() && !ok().is_open());
        assert_eq!(route.reasons(), ["pinned", "no_rule_matched"]);
        assert!(block.reasons().is_empty());
        let first = Decision::new("route", [ANY_REASON, "pinned"]);
        assert!(first.is_open());
        assert_eq!(first.reasons(), ["pinned"]);
    }

    #[rstest]
    #[case::undeclared(
        route(),
        "fill_bedrock_quota",
        "decision route has no reason \"fill_bedrock_quota\"\n  help: route declares: pinned, no_rule_matched; open_reason names a reason a policy declares"
    )]
    #[case::typo(
        route(),
        "pined",
        "decision route has no reason \"pined\"\n  help: did you mean \"pinned\"? route declares: pinned, no_rule_matched; open_reason names a reason a policy declares"
    )]
    #[case::declares_none(Decision::new("block", [ANY_REASON]), "sandbox", "decision block has no reason \"sandbox\"\n  help: block declares none; open_reason names a reason a policy declares")]
    #[case::closed(ok(), "no", "decision ok has no reason \"no\"\n  help: ok declares: yes")]
    fn reason_stays_strict_on_an_open_decision(#[case] d: Decision, #[case] name: &str, #[case] expected: &str) {
        assert_eq!(d.try_reason(name).unwrap_err().to_string(), expected);
    }

    #[rstest]
    #[case::a_reason_a_policy_declares(route(), "fill_bedrock_quota", "route.fill_bedrock_quota")]
    #[case::a_declared_reason(route(), "pinned", "route.pinned")]
    #[case::on_a_decision_that_declares_none(Decision::new("block", [ANY_REASON]), "sandbox", "block.sandbox")]
    fn open_reason_names_any_reason_a_policy_can_write(#[case] d: Decision, #[case] name: &str, #[case] expected: &str) {
        assert_eq!(d.open_reason(name).to_string(), expected);
        assert_eq!(d.try_open_reason(name).unwrap(), sigil::Outcome::new(d.name(), name));
    }

    #[rstest]
    #[case::closed(Decision::new("deny", ["banned"]), "banned", "decision deny isn't open, so it has no reason beyond the ones it declares\n  help: declare it with ANY_REASON, or use reason")]
    #[case::keyword(route(), "any", "decision route: \"any\" can't be a reason\n  help: a reason is a plain identifier, not a keyword")]
    #[case::text(
        route(),
        "fill the quota",
        "decision route: \"fill the quota\" can't be a reason\n  help: a reason is a plain identifier, not a keyword"
    )]
    #[case::nothing(Decision::new("block", [ANY_REASON]), "", "decision block: \"\" can't be a reason\n  help: a reason is a plain identifier, not a keyword")]
    fn try_open_reason_reports_a_closed_decision_and_a_name_that_cant_be_a_reason(
        #[case] d: Decision,
        #[case] name: &str,
        #[case] expected: &str,
    ) {
        assert_eq!(d.try_open_reason(name).unwrap_err().to_string(), expected);
    }

    #[test]
    #[should_panic(expected = "decision deny isn't open")]
    fn open_reason_panics_on_a_closed_decision() {
        Decision::new("deny", ["banned"]).open_reason("banned");
    }

    #[test]
    fn try_reason_reports_instead_of_panicking() {
        let d = Decision::new("notify", ["routine", "unrouted"]);
        let err = d.try_reason("nope").unwrap_err();
        assert!(err.to_string().contains("notify declares: routine, unrouted"), "{err}");
        assert_eq!(d.try_reason("routine").unwrap().to_string(), "notify.routine");
    }
}
