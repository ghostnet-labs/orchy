// Types for the wire format, built straight from ../proto with protox (a
// protobuf compiler in Rust), so no protoc install and no generated files here.
// The colours come from ../design/themes.json the same way.
fn main() {
    println!("cargo:rerun-if-changed=../proto");
    let fds = protox::compile(["orchy/v1/client.proto"], ["../proto"]).expect("the schema in ../proto compiles");
    prost_build::compile_fds(fds).expect("Rust types build from the schema");

    // The colours: design/themes.json, a theme a block, one "name": "#RRGGBB" a line.
    println!("cargo:rerun-if-changed=../design/themes.json");
    let text = std::fs::read_to_string("../design/themes.json").expect("../design/themes.json is there");
    let (mut themes, mut names): (Vec<(String, Vec<String>)>, Vec<String>) = (vec![], vec![]);
    for line in text.lines() {
        let quoted: Vec<&str> = line.split('"').skip(1).step_by(2).collect();
        match quoted[..] {
            [theme] if line.ends_with('{') => themes.push((theme.into(), vec![])),
            [name, colour] if colour.starts_with('#') => {
                if themes.len() == 1 {
                    names.push(name.into());
                }
                themes.last_mut().expect("a colour is in a theme").1.push(format!("0x{}", &colour[1..]));
            }
            _ => {}
        }
    }
    let mut out = String::new();
    for (name, colour) in names.iter().zip(&themes[0].1) {
        out += &format!("#[allow(dead_code)]\npub const {}: u32 = {colour};\n", name.to_uppercase().replace('-', "_"));
    }
    out += &format!("pub const THEMES: [(&str, [u32; {}]); {}] = [\n", names.len(), themes.len());
    for (name, colours) in &themes {
        assert_eq!(colours.len(), names.len(), "{name} has every colour");
        out += &format!("    ({name:?}, [{}]),\n", colours.join(", "));
    }
    out += "];\n";
    let to = std::path::Path::new(&std::env::var("OUT_DIR").expect("cargo sets OUT_DIR")).join("theme.rs");
    std::fs::write(to, out).expect("the theme is written");
}
