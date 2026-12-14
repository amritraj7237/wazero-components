(component
  (type $value (func (param "value" u32) (result u32)))
  (import "double" (func $double (type $value)))
  (component $child
    (alias outer 1 $value (type $value))
    (import "double" (func $double (type $value)))
    (core func $double (canon lower (func $double)))
    (core module $math
      (import "host" "double" (func $double (param i32) (result i32)))
      (func (export "add-after-double") (param i32) (result i32)
        local.get 0 call $double i32.const 1 i32.add))
    (core module $wrapper
      (import "guest" "add-after-double" (func $f (param i32) (result i32)))
      (func (export "call") (param i32) (result i32) local.get 0 call $f))
    (core instance $math (instantiate $math (with "host" (instance (export "double" (func $double))))))
    (core instance $wrapper (instantiate $wrapper (with "guest" (instance $math))))
    (func (export "call") (type $value) (canon lift (core func $wrapper "call")))
  )
  (instance $child (instantiate $child (with "double" (func $double))))
  (export "nested" (instance $child))
)
