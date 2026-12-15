require "mustache"

def message(request)
  Mustache.render("{{method}} {{{path}}} from Ruby", request)
end
