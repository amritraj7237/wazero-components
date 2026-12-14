(component
  (type $row-base (record (field "item" (option string))))
  (export $row "row" (type $row-base))
  (type $choice-base (variant (case "small" f32) (case "large" u64)))
  (export $choice "choice" (type $choice-base))
  (type $state-base (enum "ready" "done"))
  (export $state "state" (type $state-base))
  (type $permissions-base (flags "read" "write" "sync"))
  (export $permissions "permissions" (type $permissions-base))
  (type $sample-base (record
    (field "boolean" bool)
    (field "s-eight" s8)
    (field "u-eight" u8)
    (field "s-sixteen" s16)
    (field "u-sixteen" u16)
    (field "s-thirty-two" s32)
    (field "u-thirty-two" u32)
    (field "s-sixty-four" s64)
    (field "u-sixty-four" u64)
    (field "f-thirty-two" f32)
    (field "f-sixty-four" f64)
    (field "letter" char)
    (field "text" string)
    (field "bytes" (list u8))
    (field "rows" (list $row))
    (field "pair" (tuple string u32))
    (field "selected" $choice)
    (field "state" $state)
    (field "result" (result string (error u32)))
    (field "permissions" $permissions)))
  (export $sample "sample" (type $sample-base))
  (core module $guest
    (memory (export "memory") 4)
    (global $next (mut i32) (i32.const 8))
    (func (export "realloc") (param $old i32) (param $old-size i32) (param $alignment i32) (param $new-size i32) (result i32)
      (local $p i32)
      global.get $next local.get $alignment i32.const 1 i32.sub i32.add
      i32.const 0 local.get $alignment i32.sub i32.and local.tee $p
      local.get $new-size i32.add global.set $next
      local.get $old if
        local.get $p local.get $old
        local.get $old-size local.get $new-size
        local.get $old-size local.get $new-size i32.lt_u select
        memory.copy
      end
      local.get $p)
    (func (export "identity") (param i32) (result i32) local.get 0)
    (func (export "post") (param i32) i32.const 8 global.set $next))
  (core instance $guest (instantiate $guest))
  (func (export "identity") (param "sample" $sample) (result $sample)
    (canon lift (core func $guest "identity")
      (memory (core memory $guest "memory")) (realloc (core func $guest "realloc"))
      (post-return (core func $guest "post"))))
)
