// Types for the wire format, built straight from ../proto with protox (a
// protobuf compiler in Rust), so no protoc install and no generated files here.
// The colours come from ../design/theme.json the same way.
fn main() {
    println!("cargo:rerun-if-changed=../proto");
    let fds = protox::compile(["orchy/v1/client.proto"], ["../proto"]).expect("the schema in ../proto compiles");
    prost_build::compile_fds(fds).expect("Rust types build from the schema");

    // The colours: each "name": "#RRGGBB" in ../design/theme.json as a constant.
    println!("cargo:rerun-if-changed=../design/theme.json");
    let theme = std::fs::read_to_string("../design/theme.json").expect("../design/theme.json is there");
    let mut out = String::new();
    for line in theme.lines() {
        let mut parts = line.split('"').skip(1).step_by(2);
        if let (Some(name), Some(colour)) = (parts.next(), parts.next()) {
            let name = name.to_uppercase().replace('-', "_");
            out += &format!("#[allow(dead_code)]\npub const {name}: u32 = 0x{};\n", colour.trim_start_matches('#'));
        }
    }
    let to = std::path::Path::new(&std::env::var("OUT_DIR").expect("cargo sets OUT_DIR")).join("theme.rs");
    std::fs::write(to, out).expect("the theme is written");
}
