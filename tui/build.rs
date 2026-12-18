// Types for the wire format, built straight from ../proto with protox (a
// protobuf compiler in Rust), so no protoc install and no generated files here.
fn main() {
    println!("cargo:rerun-if-changed=../proto");
    let fds = protox::compile(["orchy/v1/client.proto"], ["../proto"]).expect("the schema in ../proto compiles");
    prost_build::compile_fds(fds).expect("Rust types build from the schema");
}
