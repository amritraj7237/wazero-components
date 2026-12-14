(component
  (type $error-interface (instance (export "error" (type (sub resource)))))
  (import "wasi:io/error@0.2.0" (instance $errors (type $error-interface)))
  (alias export $errors "error" (type $error))
  (type $streams-interface (instance
    (alias outer 1 $error (type $error))
    (export "error" (type $error-alias (eq $error)))
    (export "output-stream" (type $output (sub resource)))
    (type $problem (variant (case "last-operation-failed" (own $error-alias)) (case "closed")))
    (export "stream-error" (type $problem-alias (eq $problem)))
    (type $write (func (param "self" (borrow $output)) (param "contents" (list u8)) (result (result (error $problem-alias)))))
    (export "[method]output-stream.blocking-write-and-flush" (func (type $write)))
  ))
  (import "wasi:io/streams@0.2.0" (instance $streams (type $streams-interface)))
  (alias export $streams "output-stream" (type $output))
  (type $stdout-interface (instance
    (alias outer 1 $output (type $output))
    (export "output-stream" (type $output-alias (eq $output)))
    (type $get (func (result (own $output-alias))))
    (export "get-stdout" (func (type $get)))
  ))
  (import "wasi:cli/stdout@0.2.0" (instance $stdout (type $stdout-interface)))
  (core module $mem
    (memory (export "memory") 1)
    (data (i32.const 32) "Hello from WASI!\0a"))
  (core instance $mem (instantiate $mem))
  (core func $get (canon lower (func $stdout "get-stdout")))
  (core func $write (canon lower (func $streams "[method]output-stream.blocking-write-and-flush") (memory (core memory $mem "memory"))))
  (core func $drop (canon resource.drop $output))
  (core module $app
    (import "mem" "memory" (memory 1))
    (import "host" "get" (func $get (result i32)))
    (import "host" "write" (func $write (param i32 i32 i32 i32)))
    (import "host" "drop" (func $drop (param i32)))
    (func (export "run") (result i32)
      (local $handle i32)
      call $get local.tee $handle
      i32.const 32 i32.const 17 i32.const 0 call $write
      local.get $handle call $drop
      i32.const 0 i32.load8_u))
  (core instance $app (instantiate $app
    (with "mem" (instance $mem))
    (with "host" (instance (export "get" (func $get)) (export "write" (func $write)) (export "drop" (func $drop))))))
  (func $run (result (result)) (canon lift (core func $app "run")))
  (instance $command (export "run" (func $run)))
  (export "wasi:cli/run@0.2.0" (instance $command))
)
